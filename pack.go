package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// The phone version carries the catalogue inside the app. Its largest table,
// the parts of every set, is stored ready to use, because reading 1.4 million
// lines of text takes a small phone many seconds.

const packedInventory = "inventory.bin"

// packCatalog copies the catalogue in dir to out in the phone's form.
func packCatalog(dir, out string) error {
	c, err := loadCatalog(os.DirFS(dir))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(out, packedInventory))
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	var buf [binary.MaxVarintLen64]byte
	put := func(n int) { w.Write(buf[:binary.PutUvarint(buf[:], uint64(n))]) }
	put(len(c.Parts)) // the numbers below are positions in these two lists
	put(len(c.Colors))
	put(len(c.Combos))
	for _, x := range c.Combos {
		put(int(x.Part))
		put(int(x.Color))
	}
	ids := make([]int, 0, len(c.invParts))
	for id := range c.invParts {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	put(len(ids))
	for _, id := range ids {
		put(id)
		put(len(c.invParts[id]))
		for _, p := range c.invParts[id] {
			spare := 0
			if p.spare {
				spare = 1
			}
			put(int(p.combo)<<1 | spare)
			put(int(p.qty))
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, n := range catalogFiles {
		if n == "inventory_parts" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n+".csv.gz"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, n+".csv.gz"), b, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(out, "date.txt"), []byte(c.Date), 0o644)
}

// loadPacked reads what packCatalog wrote; parts and colours are loaded already.
func (c *Catalog) loadPacked(fsys fs.FS) error {
	f, err := fsys.Open(packedInventory)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<16)
	bad := errors.New("the parts catalogue is damaged")
	var fault error
	get := func(limit int) int {
		n, err := binary.ReadUvarint(r)
		if err != nil || n > uint64(limit) {
			fault = bad
			return 0
		}
		return int(n)
	}
	const many = 1 << 30
	if get(many) != len(c.Parts) || get(many) != len(c.Colors) || fault != nil {
		return bad
	}
	n := get(1 << 24)
	c.Combos = make([]Combo, 0, n)
	for i := 0; i < n && fault == nil; i++ {
		p, col := int32(get(len(c.Parts)-1)), int32(get(len(c.Colors)-1))
		c.comboOf[[2]int32{p, col}] = int32(i)
		c.Combos = append(c.Combos, Combo{Part: p, Color: col})
		c.partCombos[p] = append(c.partCombos[p], int32(i))
	}
	for i := get(1 << 24); i > 0 && fault == nil; i-- {
		id, rows := get(many), get(1<<20)
		l := make([]invPart, rows)
		for j := range l {
			x := get(2*len(c.Combos) - 1)
			l[j] = invPart{int32(x >> 1), int32(get(many)), x&1 == 1}
		}
		c.invParts[id] = l
	}
	if fault != nil {
		return fault
	}
	if _, err := r.ReadByte(); err != io.EOF {
		return bad
	}
	return nil
}
