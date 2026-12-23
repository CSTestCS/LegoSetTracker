package main

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type partRow struct {
	combo int32
	qty   Qty
	owned int // number of owned sets containing it
}

type partFilter struct {
	size               *SizeQuery
	terms              []string
	colors, cats       map[int]bool
	minF, maxF         [3]float64 // width, length, height; 0 = no limit
	minSets, maxSets   int
	minOwned, maxOwned int
	printed, trans     string
	fig                string
}

func intSet(s string) map[int]bool {
	if s == "" {
		return nil
	}
	m := map[int]bool{}
	for _, x := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(x); err == nil {
			m[n] = true
		}
	}
	return m
}

func parseFilter(v url.Values) partFilter {
	f := partFilter{
		colors: intSet(v.Get("colors")), cats: intSet(v.Get("cats")),
		minSets: atoi(v.Get("minSets")), maxSets: atoi(v.Get("maxSets")),
		minOwned: atoi(v.Get("minOwned")), maxOwned: atoi(v.Get("maxOwned")),
		printed: v.Get("printed"), trans: v.Get("trans"), fig: v.Get("fig"),
	}
	var rest string
	f.size, rest = extractSize(v.Get("q"))
	for _, w := range splitWords(rest) {
		if w != "x" {
			f.terms = append(f.terms, w)
		}
	}
	for i, k := range []string{"W", "L", "H"} {
		f.minF[i] = parseNum(v.Get("min" + k))
		f.maxF[i] = parseNum(v.Get("max" + k))
	}
	return f
}

// matchTerm: colour words must match whole words, so "red" finds red parts and
// not every "reddish brown" one or "reduced" stud. Numbers do too, except that
// three or more digits may start a part number. Other words match prefixes.
func (c *Catalog) matchTerm(t string, p *Part, col *Color) bool {
	number := strings.Trim(t, "0123456789./") == ""
	if number && len(t) >= 3 && strings.HasPrefix(p.Num, t) {
		return true
	}
	whole := number || c.colorWords[t]
	for _, list := range [2][]string{col.words, p.words} {
		for _, w := range list {
			if w == t || (!whole && strings.HasPrefix(w, t)) {
				return true
			}
		}
	}
	return false
}

func triState(want string, have bool) bool {
	return want == "" || (want == "yes") == have
}

// match reports whether a row passes everything except colour and category,
// which are returned separately so their facet counts can ignore themselves.
func (f *partFilter) match(c *Catalog, r partRow) (rest, color, cat bool) {
	cb := &c.Combos[r.combo]
	p, col := &c.Parts[cb.Part], &c.Colors[cb.Color]
	color = f.colors == nil || f.colors[col.ID]
	cat = f.cats == nil || f.cats[p.Cat]
	if !color && !cat {
		return
	}
	if (f.minSets > 0 && cb.NumSets < f.minSets) || (f.maxSets > 0 && cb.NumSets > f.maxSets) ||
		(f.minOwned > 0 && r.owned < f.minOwned) || (f.maxOwned > 0 && r.owned > f.maxOwned) ||
		!triState(f.printed, p.Printed) || !triState(f.trans, col.Trans) || !triState(f.fig, r.qty.Fig > 0) {
		return
	}
	for i, v := range [3]float64{p.Dims.W, p.Dims.L, p.Dims.H} {
		lo, hi := f.minF[i], f.maxF[i]
		if lo == 0 && hi == 0 {
			continue
		}
		// Range fields are in studs, so millimetre-sized wheels never match.
		if v == 0 || p.Dims.MM || (lo > 0 && v < lo-0.02) || (hi > 0 && v > hi+0.02) {
			return
		}
	}
	if f.size != nil && !f.size.match(p.Dims) {
		return
	}
	for _, t := range f.terms {
		if !c.matchTerm(t, p, col) {
			return
		}
	}
	return true, color, cat
}

func (c *Catalog) sortRows(rows []partRow, by string, desc bool) {
	part := func(r partRow) *Part { return &c.Parts[c.Combos[r.combo].Part] }
	color := func(r partRow) string { return c.Colors[c.Combos[r.combo].Color].Name }
	cmpF := func(a, b float64) int {
		if a < b {
			return -1
		} else if a > b {
			return 1
		}
		return 0
	}
	cmp := func(a, b partRow) int {
		switch by {
		case "color":
			return strings.Compare(color(a), color(b))
		case "category":
			return strings.Compare(c.Categories[part(a).Cat], c.Categories[part(b).Cat])
		case "size":
			return cmpF(part(a).Dims.sortKey(), part(b).Dims.sortKey())
		case "qty":
			return a.qty.N + a.qty.Spare - b.qty.N - b.qty.Spare
		case "rarity":
			return c.Combos[a.combo].NumSets - c.Combos[b.combo].NumSets
		case "owned":
			return a.owned - b.owned
		case "num":
			if lessNum(part(a).Num, part(b).Num) {
				return -1
			} else if part(a).Num != part(b).Num {
				return 1
			}
		}
		return 0
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if by == "size" { // parts without a known size always go last
			ka, kb := part(a).Dims.L == 0, part(b).Dims.L == 0
			if ka != kb {
				return kb
			}
		}
		if r := cmp(a, b); r != 0 {
			return (r < 0) != desc
		}
		if na, nb := part(a).Name, part(b).Name; na != nb {
			return (na < nb) != (desc && by == "name")
		}
		if ca, cb := color(a), color(b); ca != cb {
			return ca < cb
		}
		return a.combo < b.combo
	})
}

// queryParts runs a part search over the owned parts, or the whole catalogue.
func queryParts(c *Catalog, o *Owned, v url.Values) (rows []partRow, colors, cats map[int]int) {
	f := parseFilter(v)
	colors, cats = map[int]int{}, map[int]int{}
	visit := func(r partRow) {
		rest, okColor, okCat := f.match(c, r)
		if !rest {
			return
		}
		cb := c.Combos[r.combo]
		if okCat {
			colors[c.Colors[cb.Color].ID]++
		}
		if okColor {
			cats[c.Parts[cb.Part].Cat]++
		}
		if okCat && okColor {
			rows = append(rows, r)
		}
	}
	if v.Get("scope") == "all" {
		for i := range c.Combos {
			ci := int32(i)
			visit(partRow{ci, o.Total[ci], len(o.Combos[ci])})
		}
	} else {
		for ci, q := range o.Total {
			visit(partRow{ci, q, len(o.Combos[ci])})
		}
	}
	by := v.Get("sort")
	if by == "" {
		by = "name"
	}
	c.sortRows(rows, by, v.Get("desc") == "1")
	return
}
