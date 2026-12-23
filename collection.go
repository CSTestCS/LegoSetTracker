package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type OwnedSet struct {
	Num   string `json:"setNum"`
	Qty   int    `json:"quantity"`
	Added string `json:"added"`
	// Copies holds one state per owned copy, so len(Copies) == Qty.
	Copies []CopyState `json:"copies"`
}

// Collection is the user's own data. It is the only file that cannot be
// downloaded again, so writes are atomic and the previous version is kept.
type Collection struct {
	Version int        `json:"version"`
	Sets    []OwnedSet `json:"sets"`
	path    string
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func openCollection(dir string) (*Collection, error) {
	path := filepath.Join(dir, "collection.json")
	c := &Collection{Version: 1, path: path}
	err := readJSON(path, c)
	if err == nil {
		normalize(c.Sets)
		return c, nil
	}
	b := &Collection{Version: 1, path: path}
	bakErr := readJSON(path+".bak", b)
	normalize(b.Sets)
	if errors.Is(err, os.ErrNotExist) {
		if bakErr == nil {
			return b, nil
		}
		return c, nil
	}
	var pe *os.PathError
	if bakErr == nil && !errors.As(err, &pe) {
		// Keep the damaged file for inspection rather than overwriting it.
		os.Rename(path, path+".damaged-"+time.Now().Format("20060102-150405"))
		return b, nil
	}
	return nil, fmt.Errorf("your collection file could not be read (%s): %w", path, err)
}

// commit saves sets and only then makes them current.
func (c *Collection) commit(sets []OwnedSet) error {
	normalize(sets)
	next := Collection{Version: 1, Sets: sets}
	if old, err := os.ReadFile(c.path); err == nil && json.Valid(old) {
		if err := os.WriteFile(c.path+".bak", old, 0o644); err != nil {
			return err
		}
	}
	if err := writeJSON(c.path, next); err != nil {
		return err
	}
	c.Sets = sets
	return nil
}

func (c *Collection) index(num string) int {
	for i, s := range c.Sets {
		if s.Num == num {
			return i
		}
	}
	return -1
}

// clone copies the sets and their states; published slices are never modified.
func (c *Collection) clone() []OwnedSet {
	sets := append([]OwnedSet(nil), c.Sets...)
	for i := range sets {
		sets[i].Copies = append([]CopyState(nil), sets[i].Copies...)
	}
	return sets
}

func (c *Collection) add(nums []string) error {
	sets := c.clone()
	tmp := Collection{Sets: sets}
	for _, n := range nums {
		if i := tmp.index(n); i >= 0 {
			tmp.Sets[i].Qty++
		} else {
			tmp.Sets = append(tmp.Sets, OwnedSet{Num: n, Qty: 1, Added: time.Now().Format(time.RFC3339)})
		}
	}
	return c.commit(tmp.Sets)
}

// setQty changes how many copies are owned; zero removes the set.
func (c *Collection) setQty(num string, qty int) error {
	i := c.index(num)
	if i < 0 {
		return errors.New("that set is not in your collection")
	}
	sets := c.clone()
	if qty <= 0 {
		sets = append(sets[:i], sets[i+1:]...)
	} else {
		sets[i].Qty = qty
	}
	return c.commit(sets)
}

type SetUse struct {
	Set int // index into Owned.Sets
	Qty     // total over all owned copies
}

// Owned is the collection joined with the catalogue, rebuilt on every change.
type Owned struct {
	Sets   []OwnedSet
	Combos map[int32][]SetUse
	Total  map[int32]Qty
	Figs   map[string][]SetUse
	pieces []Qty // per set, one copy
	figs   []int
}

func buildOwned(c *Catalog, sets []OwnedSet) *Owned {
	o := &Owned{Sets: sets, Combos: map[int32][]SetUse{}, Total: map[int32]Qty{}, Figs: map[string][]SetUse{},
		pieces: make([]Qty, len(sets)), figs: make([]int, len(sets))}
	for i, s := range sets {
		ct := c.contents(s.Num)
		for ci, q := range c.all(ct) {
			o.pieces[i].N += q.N
			o.pieces[i].Spare += q.Spare
			q = Qty{q.N * s.Qty, q.Spare * s.Qty, q.Fig * s.Qty}
			o.Combos[ci] = append(o.Combos[ci], SetUse{i, q})
			t := o.Total[ci]
			o.Total[ci] = Qty{t.N + q.N, t.Spare + q.Spare, t.Fig + q.Fig}
		}
		for f, n := range ct.Figs {
			o.figs[i] += n
			o.Figs[f] = append(o.Figs[f], SetUse{i, Qty{N: n * s.Qty}})
		}
	}
	return o
}
