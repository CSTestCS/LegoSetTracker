package main

import (
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The catalogue is Rebrickable's free bulk export, kept on disk exactly as
// downloaded and loaded into memory at startup.
var catalogFiles = []string{
	"themes", "colors", "part_categories", "parts", "elements", "sets", "minifigs",
	"inventories", "inventory_parts", "inventory_sets", "inventory_minifigs",
}

type Part struct {
	Num, Name string
	Cat       int
	Material  string
	Dims      Dims
	Printed   bool
	NumSets   int // sets in the whole catalogue containing this mold in any colour
	words     []string
}

type Color struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	RGB   string `json:"rgb"`
	Trans bool   `json:"trans"`
	words []string
}

// Combo is a part in one colour: the unit everything is counted in.
type Combo struct {
	Part, Color int32 // indexes into Catalog.Parts / Catalog.Colors
	Img         string
	NumSets     int // sets in the whole catalogue containing exactly this part + colour
}

type Set struct {
	Num, Name string
	Year      int
	Theme     int
	NumParts  int
	Img       string
}

type Minifig struct {
	Num, Name string
	NumParts  int
	Img       string
	NumSets   int
}

type invPart struct {
	combo int32
	qty   int32
	spare bool
}

type subItem struct {
	num string
	qty int
}

type Catalog struct {
	Parts      []Part
	Colors     []Color
	Combos     []Combo
	Sets       map[string]*Set
	SetOrder   []string // sorted by number
	Figs       map[string]*Minifig
	Themes     map[int][2]string // id -> name, parent id
	Categories map[int]string
	Date       string

	comboOf    map[[2]int32]int32
	partIdx    map[string]int32
	partCombos map[int32][]int32
	elements   map[int32][]string // combo -> element ids
	colorWords map[string]bool
	variants   map[string][]string // "10497" -> ["10497-1"]
	packs      map[string]string   // "col03-12" -> "8803-12"
	altNum     map[string]string   // "8803-12" -> "col03-12"
	traits     map[string]figTraits
	faceUses   map[string]int // face -> number of figures in the whole catalogue

	invOf    map[string]int // set or fig number -> inventory id
	invParts map[int][]invPart
	invFigs  map[int][]subItem
	invSets  map[int][]subItem
}

func readCSV(fsys fs.FS, name string, fields int, fn func(r []string) error) error {
	f, err := fsys.Open(name + ".csv.gz")
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	r := csv.NewReader(gz)
	r.ReuseRecord = true
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	if _, err := r.Read(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if len(rec) < fields {
			return fmt.Errorf("%s: unexpected format", name)
		}
		if err := fn(rec); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

var reWord = regexp.MustCompile(`[\p{L}\p{N}]+(?:[./][\p{N}]+)*°?`)

func splitWords(s string) []string {
	w := reWord.FindAllString(strings.ToLower(s), -1)
	for i, x := range w {
		w[i] = canonWord(x)
	}
	return w
}

// canonWord maps common alternative spellings to the ones the catalogue uses.
func canonWord(w string) string {
	switch w {
	case "grey":
		return "gray"
	case "tire", "tires":
		return "tyre"
	case "center":
		return "centre"
	}
	return w
}

func loadCatalog(fsys fs.FS) (*Catalog, error) {
	c := &Catalog{
		Sets: map[string]*Set{}, Figs: map[string]*Minifig{}, Themes: map[int][2]string{},
		Categories: map[int]string{}, comboOf: map[[2]int32]int32{}, partIdx: map[string]int32{},
		partCombos: map[int32][]int32{}, elements: map[int32][]string{}, colorWords: map[string]bool{},
		variants: map[string][]string{}, invOf: map[string]int{}, invParts: map[int][]invPart{},
		invFigs: map[int][]subItem{}, invSets: map[int][]subItem{},
	}
	colorIdx := map[string]int32{}

	// The big file is decoded concurrently and resolved once parts are known.
	type rawRow struct {
		inv   int
		part  string
		color string
		qty   int32
		spare bool
		img   string
	}
	rows := make(chan []rawRow, 16)
	stop := make(chan struct{})
	var stopOnce sync.Once
	halt := func() { stopOnce.Do(func() { close(stop) }) }
	defer halt()
	_, err := fs.Stat(fsys, packedInventory)
	packed := err == nil
	var rowsErr error
	go func() {
		defer close(rows)
		batch := make([]rawRow, 0, 4096)
		send := func() error {
			select {
			case rows <- batch:
				batch = make([]rawRow, 0, 4096)
				return nil
			case <-stop:
				return errors.New("stopped")
			}
		}
		if packed {
			return
		}
		rowsErr = readCSV(fsys, "inventory_parts", 6, func(r []string) error {
			batch = append(batch, rawRow{atoi(r[0]), r[1], r[2], int32(atoi(r[3])), r[4] == "True" || r[4] == "t", r[5]})
			if len(batch) == cap(batch) {
				return send()
			}
			return nil
		})
		if rowsErr == nil {
			rowsErr = send()
		}
	}()

	steps := []func() error{
		func() error {
			return readCSV(fsys, "themes", 3, func(r []string) error {
				c.Themes[atoi(r[0])] = [2]string{r[1], r[2]}
				return nil
			})
		},
		func() error {
			return readCSV(fsys, "colors", 4, func(r []string) error {
				colorIdx[r[0]] = int32(len(c.Colors))
				w := splitWords(r[1])
				for _, x := range w {
					c.colorWords[x] = true
				}
				c.Colors = append(c.Colors, Color{atoi(r[0]), r[1], r[2], r[3] == "True" || r[3] == "t", w})
				return nil
			})
		},
		func() error {
			return readCSV(fsys, "part_categories", 2, func(r []string) error {
				c.Categories[atoi(r[0])] = r[1]
				return nil
			})
		},
		func() error {
			return readCSV(fsys, "parts", 4, func(r []string) error {
				cat := atoi(r[2])
				c.partIdx[r[0]] = int32(len(c.Parts))
				c.Parts = append(c.Parts, Part{Num: r[0], Name: r[1], Cat: cat, Material: r[3]})
				return nil
			})
		},
		func() error {
			return readCSV(fsys, "sets", 6, func(r []string) error {
				c.Sets[r[0]] = &Set{r[0], r[1], atoi(r[2]), atoi(r[3]), atoi(r[4]), r[5]}
				c.SetOrder = append(c.SetOrder, r[0])
				base := r[0]
				if i := strings.LastIndexByte(base, '-'); i > 0 {
					base = base[:i]
				}
				key := strings.ToLower(base)
				c.variants[key] = append(c.variants[key], r[0])
				return nil
			})
		},
		func() error {
			return readCSV(fsys, "minifigs", 4, func(r []string) error {
				c.Figs[r[0]] = &Minifig{Num: r[0], Name: r[1], NumParts: atoi(r[2]), Img: r[3]}
				return nil
			})
		},
	}
	for _, s := range steps {
		if err := s(); err != nil {
			return nil, err
		}
	}
	c.readPartNames()
	sort.Slice(c.SetOrder, func(i, j int) bool { return lessNum(c.SetOrder[i], c.SetOrder[j]) })
	for _, v := range c.variants {
		sort.Slice(v, func(i, j int) bool { return lessNum(v[i], v[j]) })
	}
	c.loadCollectibles()

	// A set can have several inventory versions. The newest one is the one whose
	// totals agree with the official piece count.
	ver := map[string]int{}
	if err := readCSV(fsys, "inventories", 3, func(r []string) error {
		if v := atoi(r[1]); v > ver[r[2]] {
			ver[r[2]] = v
			c.invOf[r[2]] = atoi(r[0])
		}
		return nil
	}); err != nil {
		return nil, err
	}
	used := map[int]bool{}
	for _, id := range c.invOf {
		used[id] = true
	}

	for batch := range rows {
		for _, r := range batch {
			if !used[r.inv] {
				continue
			}
			p, ok := c.partIdx[r.part]
			if !ok {
				continue
			}
			col, ok := colorIdx[r.color]
			if !ok {
				continue
			}
			k := [2]int32{p, col}
			ci, ok := c.comboOf[k]
			if !ok {
				ci = int32(len(c.Combos))
				c.comboOf[k] = ci
				c.Combos = append(c.Combos, Combo{Part: p, Color: col, Img: r.img})
				c.partCombos[p] = append(c.partCombos[p], ci)
			} else if c.Combos[ci].Img == "" {
				c.Combos[ci].Img = r.img
			}
			c.invParts[r.inv] = append(c.invParts[r.inv], invPart{ci, r.qty, r.spare})
		}
	}
	if rowsErr != nil {
		return nil, rowsErr
	}
	if packed {
		if err := c.loadPacked(fsys); err != nil {
			return nil, err
		}
	}
	sub := func(file string, dst map[int][]subItem) error {
		return readCSV(fsys, file, 3, func(r []string) error {
			id := atoi(r[0])
			if used[id] {
				dst[id] = append(dst[id], subItem{r[1], atoi(r[2])})
			}
			return nil
		})
	}
	if err := sub("inventory_minifigs", c.invFigs); err != nil {
		return nil, err
	}
	if err := sub("inventory_sets", c.invSets); err != nil {
		return nil, err
	}
	if err := readCSV(fsys, "elements", 3, func(r []string) error {
		p, ok1 := c.partIdx[r[1]]
		col, ok2 := colorIdx[r[2]]
		if ok1 && ok2 {
			if ci, ok := c.comboOf[[2]int32{p, col}]; ok {
				c.elements[ci] = append(c.elements[ci], r[0])
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(c.Sets) == 0 || len(c.Parts) == 0 || len(c.Combos) == 0 {
		return nil, errors.New("the catalogue files are empty")
	}
	if b, err := fs.ReadFile(fsys, "date.txt"); err == nil {
		c.Date = strings.TrimSpace(string(b))
	} else if fi, err := fs.Stat(fsys, "sets.csv.gz"); err == nil {
		c.Date = fi.ModTime().UTC().Format("2006-01-02")
	}
	c.countRarity()
	c.loadTraits()
	return c, nil
}

// readPartNames works out what the names of the parts say, on every processor
// core because this is the slowest step.
func (c *Catalog) readPartNames() {
	var wg sync.WaitGroup
	for some := range slices.Chunk(c.Parts, len(c.Parts)/(4*runtime.NumCPU())+1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range some {
				p := &some[i]
				p.Dims = parseDims(p.Name, p.Cat)
				p.Printed = strings.Contains(p.Name, " Print") || strings.Contains(p.Name, " Pattern")
				p.words = splitWords(p.Num + " " + p.Name + " " + c.Categories[p.Cat])
			}
		}()
	}
	wg.Wait()
}

// countRarity counts in how many distinct sets each part, colour and minifigure
// occurs, looking through minifigures and bundled sets.
func (c *Catalog) countRarity() {
	seenCombo := make([]int32, len(c.Combos))
	seenPart := make([]int32, len(c.Parts))
	for i, num := range c.SetOrder {
		mark := int32(i + 1)
		ct := c.contents(num)
		visit := func(ci int32) {
			if seenCombo[ci] != mark {
				seenCombo[ci] = mark
				c.Combos[ci].NumSets++
				if p := c.Combos[ci].Part; seenPart[p] != mark {
					seenPart[p] = mark
					c.Parts[p].NumSets++
				}
			}
		}
		for ci := range ct.Loose {
			visit(ci)
		}
		for fig := range ct.Figs {
			if f := c.Figs[fig]; f != nil {
				f.NumSets++
			}
			for _, ip := range c.invParts[c.invOf[fig]] {
				visit(ip.combo)
			}
		}
	}
}

type Qty struct {
	N     int // regular pieces, excluding spares
	Spare int
	Fig   int // how many of N belong to minifigures
}

// Contents is everything in one copy of a set.
type Contents struct {
	Loose map[int32]Qty
	Figs  map[string]int
	Subs  []subItem
}

func (c *Catalog) contents(num string) Contents {
	ct := Contents{Loose: map[int32]Qty{}, Figs: map[string]int{}}
	c.addContents(&ct, num, 1, 0)
	if id, ok := c.invOf[num]; ok {
		ct.Subs = c.invSets[id]
	}
	return ct
}

func (c *Catalog) addContents(ct *Contents, num string, mult, depth int) {
	id, ok := c.invOf[num]
	if !ok || depth > 5 { // depth guards against a set that contains itself
		return
	}
	for _, ip := range c.invParts[id] {
		q := ct.Loose[ip.combo]
		if ip.spare {
			q.Spare += int(ip.qty) * mult
		} else {
			q.N += int(ip.qty) * mult
		}
		ct.Loose[ip.combo] = q
	}
	for _, f := range c.invFigs[id] {
		ct.Figs[f.num] += f.qty * mult
	}
	for _, s := range c.invSets[id] {
		c.addContents(ct, s.num, mult*s.qty, depth+1)
	}
}

// figParts returns the pieces of one minifigure.
func (c *Catalog) figParts(fig string) map[int32]Qty {
	out := map[int32]Qty{}
	for _, ip := range c.invParts[c.invOf[fig]] {
		q := out[ip.combo]
		if ip.spare {
			q.Spare += int(ip.qty)
		} else {
			q.N += int(ip.qty)
			q.Fig += int(ip.qty)
		}
		out[ip.combo] = q
	}
	return out
}

// all merges loose and minifigure pieces.
func (c *Catalog) all(ct Contents) map[int32]Qty {
	out := make(map[int32]Qty, len(ct.Loose))
	for ci, q := range ct.Loose {
		out[ci] = q
	}
	for fig, n := range ct.Figs {
		for ci, q := range c.figParts(fig) {
			t := out[ci]
			t.N += q.N * n
			t.Fig += q.Fig * n
			t.Spare += q.Spare * n
			out[ci] = t
		}
	}
	return out
}

func (c *Catalog) themeName(id int) string {
	name := ""
	for i := 0; i < 6; i++ {
		t, ok := c.Themes[id]
		if !ok {
			break
		}
		if name == "" {
			name = t[0]
		} else {
			name = t[0] + " / " + name
		}
		if t[1] == "" {
			break
		}
		id = atoi(t[1])
	}
	return name
}

// lessNum orders set numbers numerically where possible: 9-1 < 10-1 < 10497-1.
func lessNum(a, b string) bool {
	an, ar := leadingInt(a)
	bn, br := leadingInt(b)
	if an != bn {
		return an < bn
	}
	if len(ar) != len(br) {
		return len(ar) < len(br)
	}
	return a < b
}

func leadingInt(s string) (int, string) {
	i := 0
	for i < len(s) && i < 15 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.MaxInt, s
	}
	return atoi(s[:i]), s[i:]
}

var reSetNum = regexp.MustCompile(`^#?\s*([A-Za-z0-9]+(?:[.-][A-Za-z0-9]+)*)$`)

// resolve turns what a user typed into a set number. When a number was reused
// for several sets it returns all of them so the user can choose.
func (c *Catalog) resolve(input string) (num string, options []string) {
	m := reSetNum.FindStringSubmatch(strings.TrimSpace(input))
	if m == nil {
		return "", nil
	}
	if s, ok := c.Sets[m[1]]; ok {
		return s.Num, nil
	}
	if n, ok := c.packs[colNumber(m[1])]; ok {
		return n, nil
	}
	v := c.variants[strings.ToLower(m[1])]
	if len(v) == 1 {
		return v[0], nil
	}
	return "", v
}
