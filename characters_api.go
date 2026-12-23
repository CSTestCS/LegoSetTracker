package main

import (
	"net/http"
	"sort"
	"strings"
)

func (c *Catalog) ownedFig(o *Owned, fig string) obj {
	j := c.figJSON(o, fig)
	n, in := 0, []obj{}
	for _, u := range o.Figs[fig] {
		s := c.setJSON(o.Sets[u.Set].Num)
		s["n"] = u.N
		in = append(in, s)
		n += u.N
	}
	j["qty"], j["in"] = n, in
	return j
}

// character describes a character by the figures of it that are owned.
func (l *Library) character(c *Catalog, o *Owned, id, first string) obj {
	figs := []obj{}
	qty := 0
	m := l.members(id)
	if first != "" { // show the figure in question before the others
		sort.SliceStable(m, func(i, j int) bool { return m[i] == first && m[j] != first })
	}
	for _, f := range m {
		if _, ok := o.Figs[f]; ok {
			j := c.ownedFig(o, f)
			qty += j["qty"].(int)
			figs = append(figs, j)
		}
	}
	name := l.Names[id]
	if name == "" && c.Figs[id] != nil {
		if name = figName(c.Figs[id].Name); name == "" {
			name = c.Figs[id].Name
		}
	}
	return obj{"id": id, "name": name, "figs": figs, "qty": qty}
}

func (a *App) hCharacters(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	seen := map[string]bool{}
	out := []obj{}
	for f := range o.Figs {
		if id := a.lib.char(f); !seen[id] {
			seen[id] = true
			out = append(out, a.lib.character(c, o, id, ""))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	reply(w, obj{"characters": out, "open": len(a.lib.matches(c, o, nil))})
}

type matchRequest struct {
	Figs   []string `json:"figs"` // the newly added figures; omitted = whole library
	A      string   `json:"a"`
	B      string   `json:"b"`
	Answer string   `json:"answer"` // "" asks only; yes, no or none
}

// hMatch records an answer, if there is one, and returns the next question.
func (a *App) hMatch(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in matchRequest
	if !body(w, r, &in) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	switch in.Answer {
	case "":
	case "yes", "no":
		if c.Figs[in.A] == nil || c.Figs[in.B] == nil {
			fail(w, 400, "That minifigure is not in the catalogue.")
			return
		}
		err = a.lib.edit(func(l *Library) {
			if in.Answer == "yes" {
				l.merge(in.B, in.A) // the library's character keeps its name
			} else {
				l.Different = append(l.Different, [2]string{in.A, in.B})
			}
		})
	case "none":
		err = a.lib.edit(func(l *Library) {
			for _, m := range l.matches(c, o, in.Figs) {
				l.Different = append(l.Different, [2]string{m.A, m.B})
			}
		})
	default:
		fail(w, 400, "Invalid request.")
		return
	}
	if err != nil {
		fail(w, 500, "The minifigure library could not be saved: "+err.Error())
		return
	}
	ms := a.lib.matches(c, o, in.Figs)
	res := obj{"left": len(ms)}
	if len(ms) > 0 {
		m := ms[0]
		q := obj{"a": m.A, "b": m.B, "sameName": m.SameName, "sameFace": m.Face != "", "faceUses": c.faceUses[m.Face],
			"left": a.lib.character(c, o, a.lib.char(m.A), m.A), "right": a.lib.character(c, o, a.lib.char(m.B), m.B)}
		if m.Face != "" {
			q["face"] = c.Combos[c.traits[m.A].faces[m.Face]].Img
		}
		res["question"] = q
	}
	reply(w, res)
}

func (a *App) hEditCharacter(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in struct {
		Do    string `json:"do"` // rename, merge or separate
		Fig   string `json:"fig"`
		Other string `json:"other"`
		Name  string `json:"name"`
	}
	if !body(w, r, &in) {
		return
	}
	if c.Figs[in.Fig] == nil || (in.Do == "merge" && c.Figs[in.Other] == nil) {
		fail(w, 400, "That minifigure is not in the catalogue.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.lib.edit(func(l *Library) {
		switch in.Do {
		case "rename":
			if n := strings.TrimSpace(in.Name); n != "" {
				l.Names[l.char(in.Fig)] = n
			} else {
				delete(l.Names, l.char(in.Fig))
			}
		case "merge":
			l.merge(in.Fig, in.Other)
		case "separate":
			l.separate(in.Fig)
		}
	})
	if err != nil {
		fail(w, 500, "The minifigure library could not be saved: "+err.Error())
		return
	}
	reply(w, a.lib.character(c, o, a.lib.char(in.Fig), ""))
}
