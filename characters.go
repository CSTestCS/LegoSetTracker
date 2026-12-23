package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The minifigure library groups the user's figures into characters. A figure is
// its own character until the user says it is the same as another one.
//
// A character's id is always the number of one of its figures, so figures that
// were never grouped need no entry at all.
type Library struct {
	Group     map[string]string `json:"group"`     // figure -> character id
	Names     map[string]string `json:"names"`     // character id -> chosen name
	Different [][2]string       `json:"different"` // figures the user said are not the same
	path      string
}

func openLibrary(dir string) (*Library, error) {
	l := &Library{path: filepath.Join(dir, "characters.json")}
	if err := readJSON(l.path, l); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("your minifigure library could not be read (" + l.path + "): " + err.Error())
	}
	if l.Group == nil {
		l.Group = map[string]string{}
	}
	if l.Names == nil {
		l.Names = map[string]string{}
	}
	return l, nil
}

// edit applies fn to a copy, which only replaces the library once it is saved.
func (l *Library) edit(fn func(*Library)) error {
	n := &Library{Group: maps.Clone(l.Group), Names: maps.Clone(l.Names), Different: slices.Clone(l.Different), path: l.path}
	fn(n)
	if err := writeJSON(n.path, n); err != nil {
		return err
	}
	*l = *n
	return nil
}

func (l *Library) char(fig string) string {
	if id, ok := l.Group[fig]; ok {
		return id
	}
	return fig
}

func (l *Library) members(id string) []string {
	out := []string{id}
	for f, g := range l.Group {
		if g == id && f != id {
			out = append(out, f)
		}
	}
	sort.Strings(out[1:])
	return out
}

// merge makes the characters of two figures one, keeping the first one's name.
func (l *Library) merge(a, b string) {
	ca, cb := l.char(a), l.char(b)
	if ca == cb {
		return
	}
	for _, f := range l.members(cb) {
		l.Group[f] = ca
	}
	if n := l.Names[cb]; n != "" && l.Names[ca] == "" {
		l.Names[ca] = n
	}
	delete(l.Names, cb)
	// Saying "same" overrules any earlier "not the same" inside the character.
	l.Different = slices.DeleteFunc(l.Different, func(p [2]string) bool { return l.char(p[0]) == l.char(p[1]) })
}

// separate takes one figure out of its character.
func (l *Library) separate(fig string) {
	id := l.char(fig)
	rest := slices.DeleteFunc(l.members(id), func(f string) bool { return f == fig })
	if len(rest) == 0 {
		return
	}
	if id == fig { // the character needs another figure as its id
		for _, f := range rest {
			l.Group[f] = rest[0]
		}
		if n := l.Names[fig]; n != "" {
			l.Names[rest[0]] = n
			delete(l.Names, fig)
		}
	}
	delete(l.Group, fig)
	l.Different = append(l.Different, [2]string{rest[0], fig})
}

/* Matching */

var (
	reNameEnd  = regexp.MustCompile(`(?i),| \(| - | with | in `)
	reBrackets = regexp.MustCompile(`\s*\[[^\]]*\]`)
)

// The catalogue describes unnamed figures instead: "Man, Blue Jacket" or
// "White Torso, Blue Legs". Those words are not a name two figures can share.
var notNames = map[string]bool{"man": true, "woman": true, "boy": true, "girl": true, "kid": true, "child": true,
	"baby": true, "male": true, "female": true, "minifig": true, "minifigure": true, "person": true, "torso": true}

// figName is the character part of a figure's catalogue name, or "" if unnamed:
// "Luke Skywalker, Black Robes" -> "Luke Skywalker".
func figName(full string) string {
	n := full
	if i := reNameEnd.FindStringIndex(full); i != nil {
		n = full[:i[0]]
	}
	n = strings.TrimSpace(n)
	low := strings.ToLower(n)
	if notNames[low] || strings.HasSuffix(low, " torso") {
		return ""
	}
	return n
}

const catMinifigHead, catMinidollHead = 59, 62

// faceKey identifies the face printed on a head. The same face is made on
// several head molds under unrelated part numbers whose names differ only in
// the bracketed mold, so the name is used. Blank heads have no face.
func faceKey(p *Part) string {
	if (p.Cat != catMinifigHead && p.Cat != catMinidollHead) || strings.Contains(p.Name, "[Plain]") {
		return ""
	}
	k := strings.ToLower(reBrackets.ReplaceAllString(p.Name, ""))
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(k), " print"))
}

type figTraits struct {
	name  string           // lower case; "" if unnamed
	faces map[string]int32 // face -> combo of the head
}

func (c *Catalog) loadTraits() {
	c.traits = make(map[string]figTraits, len(c.Figs))
	c.faceUses = map[string]int{}
	for num, f := range c.Figs {
		t := figTraits{name: strings.ToLower(figName(f.Name))}
		for _, ip := range c.invParts[c.invOf[num]] {
			if k := faceKey(&c.Parts[c.Combos[ip.combo].Part]); k != "" {
				if t.faces == nil {
					t.faces = map[string]int32{}
				}
				t.faces[k] = ip.combo
			}
		}
		for k := range t.faces {
			c.faceUses[k]++
		}
		c.traits[num] = t
	}
}

// Match asks whether figures A (new) and B (in the library) are one character.
type Match struct {
	A, B     string
	SameName bool
	Face     string // the shared face, or ""
}

func (m Match) score() int {
	s := 0
	if m.SameName {
		s += 2
	}
	if m.Face != "" {
		s++
	}
	return s
}

// matches lists open questions between the fresh figures and all owned ones,
// at most one per pair of characters and the most convincing first. A nil fresh
// means every figure. Two fresh figures from the same set are not compared:
// they come in one box because they are different people.
func (l *Library) matches(c *Catalog, o *Owned, fresh []string) []Match {
	isNew := func(f string) bool { return fresh == nil || slices.Contains(fresh, f) }
	if fresh == nil {
		for f := range o.Figs {
			fresh = append(fresh, f)
		}
		isNew = func(string) bool { return true }
	}
	sort.Strings(fresh)
	byName, byFace := map[string][]string{}, map[string][]string{}
	for f := range o.Figs {
		t := c.traits[f]
		if t.name != "" {
			byName[t.name] = append(byName[t.name], f)
		}
		for k := range t.faces {
			byFace[k] = append(byFace[k], f)
		}
	}
	type pair [2]string
	key := func(a, b string) pair {
		a, b = l.char(a), l.char(b)
		if a > b {
			a, b = b, a
		}
		return pair{a, b}
	}
	settled := map[pair]bool{}
	for _, d := range l.Different {
		settled[key(d[0], d[1])] = true
	}
	sameSet := func(a, b string) bool {
		for _, x := range o.Figs[a] {
			for _, y := range o.Figs[b] {
				if x.Set == y.Set {
					return true
				}
			}
		}
		return false
	}
	better := func(a, b Match) bool {
		if sa, sb := a.score(), b.score(); sa != sb {
			return sa > sb
		}
		if ua, ub := c.faceUses[a.Face], c.faceUses[b.Face]; ua != ub {
			return ua < ub // a rare face says more than a common one
		}
		if a.A != b.A {
			return a.A < b.A
		}
		return a.B < b.B
	}
	best := map[pair]Match{}
	for _, a := range fresh {
		if _, owned := o.Figs[a]; !owned {
			continue
		}
		t := c.traits[a]
		found := map[string]Match{}
		for _, b := range byName[t.name] {
			found[b] = Match{A: a, B: b, SameName: true}
		}
		for k := range t.faces {
			for _, b := range byFace[k] {
				m := found[b]
				if m.Face == "" || c.faceUses[k] < c.faceUses[m.Face] {
					m.A, m.B, m.Face = a, b, k
				}
				found[b] = m
			}
		}
		for b, m := range found {
			k := key(a, b)
			if k[0] == k[1] || settled[k] || (isNew(b) && sameSet(a, b)) {
				continue
			}
			if old, ok := best[k]; !ok || better(m, old) {
				best[k] = m
			}
		}
	}
	out := make([]Match, 0, len(best))
	for _, m := range best {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	return out
}
