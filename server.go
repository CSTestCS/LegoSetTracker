package main

import (
	"embed"
	"encoding/csv"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

type obj = map[string]any

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(obj{"error": msg})
}

// handler serves the UI. It is only bound to the loopback interface; the host
// and header checks also stop other web pages from talking to it.
func (a *App) handler(host string) http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /api/status", a.hStatus)
	mux.HandleFunc("POST /api/catalog/update", a.hUpdate)
	mux.HandleFunc("GET /api/collection", a.ready(a.hCollection))
	mux.HandleFunc("GET /api/suggest", a.ready(a.hSuggest))
	mux.HandleFunc("POST /api/sets", a.ready(a.hAddSets))
	mux.HandleFunc("POST /api/sets/quantity", a.ready(a.hQuantity))
	mux.HandleFunc("POST /api/sets/remove-copy", a.ready(a.hRemoveCopy))
	mux.HandleFunc("POST /api/sets/status", a.ready(a.hStatusSet))
	mux.HandleFunc("POST /api/sets/found", a.ready(a.hFound))
	mux.HandleFunc("POST /api/sets/reset", a.ready(a.hReset))
	mux.HandleFunc("GET /api/set", a.ready(a.hSet))
	mux.HandleFunc("GET /api/set/instructions", a.online(a.hInstructions))
	mux.HandleFunc("GET /api/set/alternates", a.online(a.hAlternates))
	mux.HandleFunc("GET /api/parts", a.ready(a.hParts))
	mux.HandleFunc("GET /api/part", a.ready(a.hPart))
	mux.HandleFunc("GET /api/minifig", a.ready(a.hMinifig))
	mux.HandleFunc("GET /api/settings", a.hSettings)
	mux.HandleFunc("POST /api/settings", a.online(a.hSaveSettings))
	mux.HandleFunc("POST /api/settings/brickowl", a.online(a.hSaveBrickOwl))
	mux.HandleFunc("GET /api/value", a.online(a.ready(a.hValue)))
	mux.HandleFunc("POST /api/pdf", a.online(a.hSavePDF))
	mux.HandleFunc("GET /pdf/{id}", a.servePDF(a.pdfDir()))
	mux.HandleFunc("GET /api/set/pdfs", a.hAttached)
	mux.HandleFunc("POST /api/set/pdfs", a.ready(a.hAttach))
	mux.HandleFunc("POST /api/set/pdfs/remove", a.hDetach)
	mux.HandleFunc("GET /pdf/attached/{id}", a.servePDF(a.attachDir()))
	mux.HandleFunc("GET /api/characters", a.ready(a.hCharacters))
	mux.HandleFunc("POST /api/characters/match", a.ready(a.hMatch))
	mux.HandleFunc("POST /api/characters/edit", a.ready(a.hEditCharacter))
	mux.HandleFunc("POST /api/open", a.hOpen)
	mux.HandleFunc("GET /export/sets.csv", a.ready(a.hExportSets))
	mux.HandleFunc("GET /export/parts.csv", a.ready(a.hExportParts))
	mux.HandleFunc("GET /export/all", a.ready(a.hExportAll))
	mux.HandleFunc("POST /api/import", a.ready(a.hImport))
	mux.HandleFunc("POST /api/import/undo", a.ready(a.hUndoImport))
	mux.HandleFunc("GET /pic", a.hPicture)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-App") != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if !strings.HasPrefix(r.URL.Path, "/pdf/") {
			h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://cdn.rebrickable.com https://*.lego.com; frame-src 'self'; frame-ancestors 'none'")
			h.Set("Cache-Control", "no-cache")
		}
		mux.ServeHTTP(w, r)
	})
}

// online refuses requests that need the internet in the phone version.
func (a *App) online(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.offline {
			fail(w, http.StatusServiceUnavailable, "This app works without the internet.")
			return
		}
		fn(w, r)
	}
}

type readyFn func(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned)

// ready hands a consistent snapshot to the handler. Catalog and Owned are never
// modified after they are published, so no lock is held while handling.
func (a *App) ready(fn readyFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		c, o := a.cat, a.owned
		a.mu.RUnlock()
		if c == nil {
			fail(w, http.StatusServiceUnavailable, "The parts catalogue is not loaded yet.")
			return
		}
		fn(w, r, c, o)
	}
}

func (a *App) hStatus(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := obj{"ready": a.cat != nil, "busy": a.loading, "error": a.lastErr,
		"downloading": a.downloading.Load(), "done": a.dlDone.Load(), "total": a.dlTotal.Load(), "offline": a.offline}
	if a.cat != nil {
		s["date"] = a.cat.Date
		s["sets"], s["parts"], s["minifigs"] = len(a.cat.Sets), len(a.cat.Parts), len(a.cat.Figs)
	}
	reply(w, s)
}

func (a *App) hUpdate(w http.ResponseWriter, r *http.Request) {
	reply(w, obj{"started": a.update()})
}

func (c *Catalog) setJSON(num string) obj {
	s := c.Sets[num]
	if s == nil {
		return obj{"num": num, "name": "Unknown set", "year": 0, "theme": "", "numParts": 0, "img": "", "missing": true}
	}
	return obj{"num": s.Num, "name": s.Name, "year": s.Year, "theme": c.themeName(s.Theme), "numParts": s.NumParts, "img": s.Img, "alt": c.altNum[num]}
}

func (c *Catalog) partJSON(ci int32) obj {
	cb := c.Combos[ci]
	p, col := &c.Parts[cb.Part], &c.Colors[cb.Color]
	return obj{"part": p.Num, "name": p.Name, "cat": p.Cat, "category": c.Categories[p.Cat], "img": cb.Img,
		"color": col, "size": p.Dims.String(), "sizeKey": p.Dims.sortKey(), "sets": cb.NumSets}
}

func (o *Owned) uses(us []SetUse, skip string) [][2]any {
	out := [][2]any{}
	for _, u := range us {
		if s := o.Sets[u.Set]; s.Num != skip {
			out = append(out, [2]any{s.Num, u.N + u.Spare})
		}
	}
	return out
}

func (a *App) hCollection(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	list := []obj{}
	pieces, spares, figs, copies := 0, 0, 0, 0
	for i, s := range o.Sets {
		j := c.setJSON(s.Num)
		j["qty"], j["added"], j["pieces"], j["figs"] = s.Qty, s.Added, o.pieces[i].N, o.figs[i]
		j["copies"] = c.copiesJSON(s, false)
		list = append(list, j)
		copies += s.Qty
		pieces += o.pieces[i].N * s.Qty
		spares += o.pieces[i].Spare * s.Qty
		figs += o.figs[i] * s.Qty
	}
	reply(w, obj{"sets": list, "copies": copies, "pieces": pieces, "spares": spares,
		"minifigs": figs, "uniqueParts": len(o.Total), "uniqueFigs": len(o.Figs)})
}

func (a *App) hSuggest(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	out := []obj{}
	if len(q) >= 2 {
		words, col := strings.Fields(q), colNumber(q)
		var byName []string
		for _, n := range c.SetOrder {
			if strings.HasPrefix(strings.ToLower(n), q) || len(col) > 4 && strings.HasPrefix(c.altNum[n], col) {
				if out = append(out, c.setJSON(n)); len(out) == 8 {
					break
				}
				continue
			}
			name, ok := strings.ToLower(c.Sets[n].Name), true
			for _, x := range words {
				ok = ok && strings.Contains(name, x)
			}
			if ok {
				byName = append(byName, n)
			}
		}
		// Bigger sets first: books and key chains share names with real sets.
		sort.SliceStable(byName, func(i, j int) bool { return c.Sets[byName[i]].NumParts > c.Sets[byName[j]].NumParts })
		for _, n := range byName {
			if len(out) == 8 {
				break
			}
			out = append(out, c.setJSON(n))
		}
	}
	reply(w, out)
}

func (a *App) mutate(fn func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := fn(); err != nil {
		return err
	}
	a.owned = buildOwned(a.cat, a.coll.Sets)
	return nil
}

func body(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		fail(w, 400, "Invalid request.")
		return false
	}
	return true
}

func (a *App) hAddSets(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in struct {
		Input string `json:"input"`
	}
	if !body(w, r, &in) {
		return
	}
	added, notFound, ambiguous := []obj{}, []string{}, []obj{}
	var nums []string
	for _, t := range strings.FieldsFunc(in.Input, func(r rune) bool { return strings.ContainsRune(" ,;\r\n\t", r) }) {
		num, opts := c.resolve(t)
		switch {
		case num != "":
			nums = append(nums, num)
			added = append(added, c.setJSON(num))
		case len(opts) > 0:
			js := []obj{}
			for _, x := range opts {
				js = append(js, c.setJSON(x))
			}
			ambiguous = append(ambiguous, obj{"input": t, "options": js, "series": c.altNum[opts[len(opts)/2]] != ""})
		default:
			notFound = append(notFound, t)
		}
	}
	newFigs := []string{} // figures that were not in the library before
	if len(nums) > 0 {
		var before *Owned
		if err := a.mutate(func() error { before = a.owned; return a.coll.add(nums) }); err != nil {
			fail(w, 500, "Your collection could not be saved: "+err.Error())
			return
		}
		for _, n := range nums {
			for f := range c.contents(n).Figs {
				if _, had := before.Figs[f]; !had && !slices.Contains(newFigs, f) {
					newFigs = append(newFigs, f)
				}
			}
		}
	}
	reply(w, obj{"added": added, "notFound": notFound, "ambiguous": ambiguous, "newFigs": newFigs})
}

func (a *App) hQuantity(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in struct {
		Num string `json:"num"`
		Qty int    `json:"qty"`
	}
	if !body(w, r, &in) {
		return
	}
	if in.Qty < 0 || in.Qty > 9999 {
		fail(w, 400, "Enter a quantity between 0 and 9999.")
		return
	}
	if err := a.mutate(func() error { return a.coll.setQty(in.Num, in.Qty) }); err != nil {
		fail(w, 500, err.Error())
		return
	}
	reply(w, obj{"ok": true})
}

// copiesJSON describes each copy's status and, while incomplete, its progress.
func (c *Catalog) copiesJSON(s OwnedSet, detail bool) []obj {
	out := []obj{}
	var need map[string]int
	for _, cp := range s.Copies {
		j := obj{"status": cp.Status}
		if detail || cp.Status == statusIncomplete {
			if need == nil {
				need = c.required(s.Num)
			}
			j["have"], j["need"] = foundCount(cp.Found, need)
		}
		if detail {
			f := cp.Found
			if f == nil {
				f = map[string]int{}
			}
			j["found"] = f
		}
		out = append(out, j)
	}
	return out
}

type copyRequest struct {
	Num    string         `json:"num"`
	Copy   int            `json:"copy"`
	Status string         `json:"status"`
	Items  map[string]int `json:"items"`
}

// changeCopy runs an edit that affects a copy's state but not what is owned, so
// the part totals do not have to be rebuilt. It answers with the new state.
func (a *App) changeCopy(w http.ResponseWriter, c *Catalog, num string, fn func() (CopyState, error)) {
	a.mu.Lock()
	st, err := fn()
	if err == nil {
		o := *a.owned
		o.Sets = a.coll.Sets
		a.owned = &o
	}
	a.mu.Unlock()
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, c.copiesJSON(OwnedSet{Num: num, Copies: []CopyState{st}}, true)[0])
}

func (a *App) hStatusSet(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in copyRequest
	if body(w, r, &in) {
		a.changeCopy(w, c, in.Num, func() (CopyState, error) { return a.coll.setStatus(in.Num, in.Copy, in.Status) })
	}
}

func (a *App) hFound(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in copyRequest
	if body(w, r, &in) {
		need := c.required(in.Num)
		a.changeCopy(w, c, in.Num, func() (CopyState, error) { return a.coll.markFound(in.Num, in.Copy, in.Items, need) })
	}
}

func (a *App) hReset(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in copyRequest
	if body(w, r, &in) {
		a.changeCopy(w, c, in.Num, func() (CopyState, error) { return a.coll.resetFound(in.Num, in.Copy) })
	}
}

func (a *App) hRemoveCopy(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	var in copyRequest
	if !body(w, r, &in) {
		return
	}
	if err := a.mutate(func() error { return a.coll.removeCopy(in.Num, in.Copy) }); err != nil {
		fail(w, 500, err.Error())
		return
	}
	reply(w, obj{"ok": true})
}

// sharedPart is a part row plus the other owned sets that contain it, both in
// the same colour and as the same mold in other colours.
func (c *Catalog) sharedPart(o *Owned, ci int32, q Qty, self string) obj {
	j := c.partJSON(ci)
	j["qty"], j["spare"] = q.N, q.Spare
	j["key"], j["need"] = c.pieceKey(ci, ""), q.N
	j["shared"] = o.uses(o.Combos[ci], self)
	other := map[int]bool{}
	for _, x := range c.partCombos[c.Combos[ci].Part] {
		if x != ci {
			for _, u := range o.Combos[x] {
				if o.Sets[u.Set].Num != self {
					other[u.Set] = true
				}
			}
		}
	}
	idx := make([]int, 0, len(other))
	for i := range other {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	nums := []string{}
	for _, i := range idx {
		nums = append(nums, o.Sets[i].Num)
	}
	j["otherColors"] = nums
	return j
}

func (c *Catalog) sharedParts(o *Owned, m map[int32]Qty, self string) []obj {
	out := make([]obj, 0, len(m))
	for ci, q := range m {
		out = append(out, c.sharedPart(o, ci, q, self))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a["name"] != b["name"] {
			return a["name"].(string) < b["name"].(string)
		}
		return a["color"].(*Color).Name < b["color"].(*Color).Name
	})
	return out
}

func (c *Catalog) figJSON(o *Owned, fig string) obj {
	f := c.Figs[fig]
	if f == nil {
		return obj{"num": fig, "name": fig, "img": "", "numParts": 0, "sets": 0}
	}
	return obj{"num": f.Num, "name": f.Name, "img": f.Img, "numParts": f.NumParts, "sets": f.NumSets}
}

func (a *App) hSet(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	num := r.URL.Query().Get("num")
	if c.Sets[num] == nil {
		fail(w, 404, "That set is not in the catalogue.")
		return
	}
	j := c.setJSON(num)
	if p, ok := a.prices.get(num); ok {
		j["price"] = p
	}
	qty := 0
	copies := []obj{}
	for _, s := range o.Sets {
		if s.Num == num {
			qty, copies = s.Qty, c.copiesJSON(s, true)
		}
	}
	ct := c.contents(num)
	figs := []obj{}
	for f, n := range ct.Figs {
		fj := c.figJSON(o, f)
		fj["qty"] = n
		fj["shared"] = o.uses(o.Figs[f], num)
		parts := c.sharedParts(o, c.figParts(f), num)
		for _, p := range parts { // checked separately from the set's loose pieces
			p["key"], p["need"] = f+"|"+p["key"].(string), p["need"].(int)*n
		}
		fj["parts"] = parts
		figs = append(figs, fj)
	}
	sort.Slice(figs, func(i, k int) bool { return figs[i]["num"].(string) < figs[k]["num"].(string) })
	subs := []obj{}
	for _, s := range ct.Subs {
		sj := c.setJSON(s.num)
		sj["qty"] = s.qty
		subs = append(subs, sj)
	}
	names := map[string]string{}
	for _, s := range o.Sets {
		if x := c.Sets[s.Num]; x != nil {
			names[s.Num] = x.Name
		}
	}
	j["qty"], j["parts"], j["figs"], j["subsets"], j["names"] = qty, c.sharedParts(o, ct.Loose, num), figs, subs, names
	j["copies"] = copies
	reply(w, j)
}

func (a *App) hInstructions(w http.ResponseWriter, r *http.Request) {
	num := r.URL.Query().Get("num")
	if reSetNum.FindString(num) != num || num == "" {
		fail(w, 400, "Invalid set number.")
		return
	}
	cache := filepath.Join(a.pdfDir(), "list-"+num+".json")
	var saved Instructions
	have := readJSON(cache, &saved) == nil
	ins := &saved
	stale := ""
	if !have || time.Since(saved.Fetched) > 30*24*time.Hour || len(saved.Booklets) == 0 || r.URL.Query().Get("refresh") == "1" {
		fresh, err := fetchInstructions(r.Context(), a.legoURL, num)
		switch {
		case err == nil:
			ins = fresh
			if os.MkdirAll(a.pdfDir(), 0o755) == nil {
				writeJSON(cache, fresh)
			}
		case have && len(saved.Booklets) > 0:
			stale = err.Error()
		default:
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	for i := range ins.Booklets {
		_, err := os.Stat(filepath.Join(a.pdfDir(), pdfID(ins.Booklets[i].URL)+".pdf"))
		ins.Booklets[i].Saved = err == nil
	}
	if ins.Booklets == nil {
		ins.Booklets = []Booklet{}
	}
	reply(w, obj{"booklets": ins.Booklets, "warning": stale})
}

func (a *App) hAlternates(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	key := a.settings.RebrickableKey
	a.mu.RUnlock()
	if key == "" {
		reply(w, obj{"needsKey": true, "builds": []AltBuild{}})
		return
	}
	b, err := fetchAltBuilds(r.Context(), a.rebrickURL, key, r.URL.Query().Get("num"))
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, obj{"builds": b})
}

func (a *App) hParts(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	v := r.URL.Query()
	rows, colors, cats := queryParts(c, o, v)
	pieces := 0
	for _, x := range rows {
		pieces += x.qty.N + x.qty.Spare
	}
	off := max(atoi(v.Get("offset")), 0)
	lo := min(off, len(rows))
	hi := min(lo+100, len(rows))
	out := []obj{}
	for _, x := range rows[lo:hi] {
		j := c.partJSON(x.combo)
		j["qty"], j["spare"], j["owned"] = x.qty.N, x.qty.Spare, x.owned
		out = append(out, j)
	}
	res := obj{"rows": out, "total": len(rows), "pieces": pieces}
	if off == 0 {
		cl, ct := []obj{}, []obj{}
		for i := range c.Colors {
			if n := colors[c.Colors[i].ID]; n > 0 {
				cl = append(cl, obj{"id": c.Colors[i].ID, "name": c.Colors[i].Name, "rgb": c.Colors[i].RGB, "trans": c.Colors[i].Trans, "n": n})
			}
		}
		for id, n := range cats {
			ct = append(ct, obj{"id": id, "name": c.Categories[id], "n": n})
		}
		byName := func(l []obj) func(i, j int) bool {
			return func(i, j int) bool { return l[i]["name"].(string) < l[j]["name"].(string) }
		}
		sort.Slice(cl, byName(cl))
		sort.Slice(ct, byName(ct))
		res["colors"], res["cats"] = cl, ct
	}
	reply(w, res)
}

func (a *App) hPart(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	pi, ok := c.partIdx[r.URL.Query().Get("part")]
	if !ok {
		fail(w, 404, "That part is not in the catalogue.")
		return
	}
	want := atoi(r.URL.Query().Get("color"))
	var res obj
	others := []obj{}
	for _, ci := range c.partCombos[pi] {
		if c.Colors[c.Combos[ci].Color].ID == want {
			res = c.partJSON(ci)
			q := o.Total[ci]
			res["qty"], res["spare"], res["fig"] = q.N, q.Spare, q.Fig
			res["elements"] = c.elements[ci]
			in := []obj{}
			for _, u := range o.Combos[ci] {
				s := c.setJSON(o.Sets[u.Set].Num)
				s["n"], s["spare"] = u.N, u.Spare
				in = append(in, s)
			}
			res["in"] = in
		} else {
			cb := c.Combos[ci]
			q := o.Total[ci]
			others = append(others, obj{"color": c.Colors[cb.Color], "qty": q.N + q.Spare, "sets": cb.NumSets})
		}
	}
	if res == nil {
		fail(w, 404, "That part does not exist in this colour.")
		return
	}
	sort.Slice(others, func(i, j int) bool {
		if qi, qj := others[i]["qty"].(int), others[j]["qty"].(int); qi != qj {
			return qi > qj
		}
		return others[i]["sets"].(int) > others[j]["sets"].(int)
	})
	res["others"], res["moldSets"], res["material"] = others, c.Parts[pi].NumSets, c.Parts[pi].Material
	reply(w, res)
}

func (a *App) hMinifig(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	num := r.URL.Query().Get("num")
	if c.Figs[num] == nil {
		fail(w, 404, "That minifigure is not in the catalogue.")
		return
	}
	j := c.figJSON(o, num)
	n := 0
	in := []obj{}
	for _, u := range o.Figs[num] {
		s := c.setJSON(o.Sets[u.Set].Num)
		s["n"], s["spare"] = u.N, 0
		in = append(in, s)
		n += u.N
	}
	j["qty"], j["in"], j["parts"] = n, in, c.sharedParts(o, c.figParts(num), "")
	reply(w, j)
}

func (a *App) hSettings(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	reply(w, obj{"hasKey": a.settings.RebrickableKey != "", "hasBrickOwl": a.settings.BrickOwlKey != "", "dataDir": a.dataDir, "cacheDir": a.cacheDir, "undo": a.undoTime()})
}

func (a *App) hSaveSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"rebrickableKey"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := a.saveSettings(func(s *Settings) { s.RebrickableKey = strings.TrimSpace(in.Key) }); err != nil {
		fail(w, 500, "Settings could not be saved: "+err.Error())
		return
	}
	reply(w, obj{"ok": true})
}

func (a *App) hSavePDF(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if !body(w, r, &in) {
		return
	}
	if !legoHost(in.URL) {
		fail(w, 400, "Only LEGO.com booklets can be opened here.")
		return
	}
	a.pdfMu.Lock()
	defer a.pdfMu.Unlock()
	id, err := savePDF(r.Context(), a.pdfDir(), in.URL)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, obj{"path": "/pdf/" + id})
}

var rePDFID = regexp.MustCompile(`^[0-9a-f]{24}$`)

func (a *App) servePDF(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !rePDFID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		http.ServeFile(w, r, filepath.Join(dir, id+".pdf"))
	}
}

func (a *App) hOpen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if !body(w, r, &in) {
		return
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		fail(w, 400, "That link cannot be opened.")
		return
	}
	if err := a.openURL(u.String()); err != nil {
		fail(w, 500, "Your browser could not be opened.")
		return
	}
	reply(w, obj{"ok": true})
}

func csvOut(w http.ResponseWriter, name string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Write([]byte("\ufeff")) // lets Excel detect UTF-8
	csv.NewWriter(w).WriteAll(rows)
}

func (a *App) hExportSets(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	rows := [][]string{{"Set number", "Name", "Year", "Theme", "Pieces", "Quantity", "Status"}}
	for _, s := range o.Sets {
		x := c.Sets[s.Num]
		if x == nil {
			x = &Set{Num: s.Num}
		}
		st := []string{}
		for _, cp := range s.Copies {
			st = append(st, statusLabel(cp.Status))
		}
		rows = append(rows, []string{s.Num, x.Name, strconv.Itoa(x.Year), c.themeName(x.Theme), strconv.Itoa(x.NumParts), strconv.Itoa(s.Qty), strings.Join(st, ", ")})
	}
	csvOut(w, "my-sets.csv", rows)
}

func (a *App) hExportParts(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	list, _, _ := queryParts(c, o, r.URL.Query())
	rows := [][]string{{"Part number", "Name", "Color", "Category", "Size", "Quantity", "Spares", "Owned sets", "LEGO sets containing it"}}
	for _, x := range list {
		cb := c.Combos[x.combo]
		p := &c.Parts[cb.Part]
		rows = append(rows, []string{p.Num, p.Name, c.Colors[cb.Color].Name, c.Categories[p.Cat], p.Dims.String(),
			strconv.Itoa(x.qty.N), strconv.Itoa(x.qty.Spare), strconv.Itoa(x.owned), strconv.Itoa(cb.NumSets)})
	}
	csvOut(w, "my-parts.csv", rows)
}
