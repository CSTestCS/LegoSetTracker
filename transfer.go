package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// An export is a zip with collection.json and, for the phone version, which
// cannot download anything, pictures of the user's sets and minifigures.
type Export struct {
	App        string            `json:"app"`
	Format     int               `json:"format"`
	Exported   string            `json:"exported"`
	Sets       []OwnedSet        `json:"sets"`
	Characters exportedLibrary   `json:"characters"`
	pictures   map[string][]byte // only while writing
}

type exportedLibrary struct {
	Group     map[string]string `json:"group"`
	Names     map[string]string `json:"names"`
	Different [][2]string       `json:"different"`
}

const (
	exportFormat = 1
	exportJSON   = "collection.json"
	maxImport    = 1 << 30
	maxPicture   = 4 << 20
	keepBackups  = 10
	backupName   = "20060102-150405.000000"
)

var errNotExport = errors.New("this is not a file exported by Lego Set Tracker")

func (a *App) snapshot() Export { // the caller holds a.mu
	return Export{App: appName, Format: exportFormat, Exported: time.Now().Format(time.RFC3339),
		Sets: a.coll.Sets, Characters: exportedLibrary{a.lib.Group, a.lib.Names, a.lib.Different}}
}

func writeExportJSON(z *zip.Writer, e Export) error {
	w, err := z.Create(exportJSON)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	return enc.Encode(e)
}

/* ---------- Pictures ---------- */

func pictureName(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:12])
}

func (a *App) pictureDir() string { return filepath.Join(a.dataDir, "pictures") }

// smallPicture is the address of Rebrickable's resized copy of an image.
func smallPicture(u string) string {
	const media = "https://cdn.rebrickable.com/media/"
	if !strings.HasPrefix(u, media) || strings.Contains(u, "/thumbs/") {
		return u
	}
	return media + "thumbs/" + u[len(media):] + "/800x800p." + u[strings.LastIndexByte(u, '.')+1:]
}

func fetchPicture(ctx context.Context, u string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := httpGet(ctx, u, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxPicture+1))
	if err == nil && (res.StatusCode != 200 || len(b) > maxPicture || !isPicture(b)) {
		err = errors.New("not a picture")
	}
	return b, err
}

func isPicture(b []byte) bool {
	switch http.DetectContentType(b) {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}

// ownedPictures lists the images of every owned set and minifigure.
func ownedPictures(c *Catalog, o *Owned) []string {
	seen := map[string]bool{}
	for _, s := range o.Sets {
		if x := c.Sets[s.Num]; x != nil {
			seen[x.Img] = true
		}
	}
	for f := range o.Figs {
		if x := c.Figs[f]; x != nil {
			seen[x.Img] = true
		}
	}
	delete(seen, "")
	out := make([]string, 0, len(seen))
	for u := range seen {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// writePictures adds what can be downloaded. If the connection is gone it gives
// up quickly: the list itself is the important part and is already written.
func (a *App) writePictures(ctx context.Context, z *zip.Writer, urls []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type pic struct {
		name string
		data []byte
	}
	work, done := make(chan string), make(chan pic)
	go func() {
		defer close(work)
		for _, u := range urls {
			select {
			case work <- u:
			case <-ctx.Done():
				return
			}
		}
	}()
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for u := range work {
				b, err := a.fetchPic(ctx, smallPicture(u))
				if err != nil && smallPicture(u) != u {
					b, err = a.fetchPic(ctx, u)
				}
				if err != nil {
					b = nil
				}
				done <- pic{pictureName(u), b}
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	missed := 0 // in a row
	var failed error
	for p := range done { // always drained, so no worker is left behind
		if p.data == nil {
			if missed++; missed >= 12 {
				cancel()
			}
			continue
		}
		missed = 0
		if failed != nil {
			continue
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: "pictures/" + p.name, Method: zip.Store})
		if err == nil {
			_, err = w.Write(p.data)
		}
		if failed = err; err != nil {
			cancel()
		}
	}
	return failed
}

// hPicture serves a picture that came with an import.
func (a *App) hPicture(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(filepath.Join(a.pictureDir(), pictureName(r.URL.Query().Get("u"))))
	if err != nil || !isPicture(b) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Write(b)
}

/* ---------- Export ---------- */

func (a *App) hExportAll(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	a.mu.RLock()
	e := a.snapshot()
	b, err := json.Marshal(e.Characters) // the library's maps may change once unlocked
	a.mu.RUnlock()
	if err == nil {
		e.Characters = exportedLibrary{}
		err = json.Unmarshal(b, &e.Characters)
	}
	if err != nil {
		fail(w, 500, "The export could not be created: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment")
	z := zip.NewWriter(w)
	err = writeExportJSON(z, e)
	if err == nil && r.URL.Query().Get("pictures") != "" && !a.offline {
		err = a.writePictures(r.Context(), z, ownedPictures(c, o))
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		panic(http.ErrAbortHandler) // a cut-off download is better than a damaged file that looks fine
	}
}

/* ---------- Import ---------- */

var (
	reSetID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)
	rePicture = regexp.MustCompile(`^pictures/([0-9a-f]{24})$`)
)

// readExport checks a file completely before anything is changed.
func readExport(z *zip.Reader) (*Export, error) {
	f, err := z.Open(exportJSON)
	if err != nil {
		return nil, errNotExport
	}
	defer f.Close()
	const limit = 64 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return nil, errors.New("this file is damaged")
	}
	var e Export
	if json.Unmarshal(b, &e) != nil || e.App != appName {
		return nil, errNotExport
	}
	if e.Format > exportFormat {
		return nil, errors.New("this file comes from a newer version of Lego Set Tracker. Update this app first")
	}
	seen := map[string]bool{}
	for i := range e.Sets {
		s := &e.Sets[i]
		if !reSetID.MatchString(s.Num) || seen[s.Num] || s.Qty < 1 || s.Qty > 9999 {
			return nil, errors.New("this file is damaged: the entry for set " + s.Num + " is not valid")
		}
		seen[s.Num] = true
		for _, cp := range s.Copies {
			for k, n := range cp.Found {
				if n <= 0 {
					delete(cp.Found, k)
				}
			}
		}
	}
	normalize(e.Sets)
	e.Characters = e.Characters.clean()
	return &e, nil
}

// clean restores the library's rules in data that may have been edited by hand:
// a character's id is one of its own figures, and only characters have names.
func (x exportedLibrary) clean() exportedLibrary {
	l := &Library{Group: map[string]string{}, Names: map[string]string{}}
	figs := make([]string, 0, len(x.Group))
	for f := range x.Group {
		figs = append(figs, f)
	}
	sort.Strings(figs)
	for _, f := range figs {
		if id := x.Group[f]; reSetID.MatchString(f) && reSetID.MatchString(id) {
			l.merge(id, f)
		}
	}
	for id, n := range x.Names {
		if n = strings.TrimSpace(n); n != "" && len(n) <= 400 && reSetID.MatchString(id) {
			if c := l.char(id); c == id || l.Names[c] == "" {
				l.Names[c] = n
			}
		}
	}
	for _, p := range x.Different {
		if reSetID.MatchString(p[0]) && reSetID.MatchString(p[1]) && l.char(p[0]) != l.char(p[1]) {
			l.Different = append(l.Different, p)
		}
	}
	return exportedLibrary{l.Group, l.Names, l.Different}
}

// addMissing takes over sets the user does not have yet, and character answers
// that do not contradict the ones given here.
func (e *Export) addMissing(have []OwnedSet, l *Library) (sets []OwnedSet, added []string) {
	sets = slices.Clone(have)
	owned := map[string]bool{}
	for _, s := range have {
		owned[s.Num] = true
	}
	for _, s := range e.Sets {
		if !owned[s.Num] {
			sets, added = append(sets, s), append(added, s.Num)
		}
	}
	x := e.Characters
	figs := make([]string, 0, len(x.Group))
	for f := range x.Group {
		figs = append(figs, f)
	}
	sort.Strings(figs)
	apart := func(a, b string) bool {
		return slices.ContainsFunc(l.Different, func(p [2]string) bool {
			c, d := l.char(p[0]), l.char(p[1])
			return c == a && d == b || c == b && d == a
		})
	}
	for _, f := range figs {
		if a, b := l.char(x.Group[f]), l.char(f); a != b && !apart(a, b) {
			l.merge(a, b)
		}
	}
	for id, n := range x.Names {
		if c := l.char(id); l.Names[c] == "" {
			l.Names[c] = n
		}
	}
	for _, p := range x.Different {
		if a, b := l.char(p[0]), l.char(p[1]); a != b && !apart(a, b) {
			l.Different = append(l.Different, p)
		}
	}
	return sets, added
}

func (a *App) backupDir() string { return filepath.Join(a.dataDir, "before-import") }

func (a *App) backups() []string { // oldest first: the names are times
	l, _ := filepath.Glob(filepath.Join(a.backupDir(), "*.zip"))
	sort.Strings(l)
	return l
}

// undoTime says when the last import happened, or "" if there is none to undo.
func (a *App) undoTime() string {
	l := a.backups()
	if len(l) == 0 {
		return ""
	}
	t, err := time.Parse(backupName, strings.TrimSuffix(filepath.Base(l[len(l)-1]), ".zip"))
	if err != nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// backup saves the current list as an ordinary export; the caller holds a.mu.
func (a *App) backup() (string, error) {
	if err := os.MkdirAll(a.backupDir(), 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(a.backupDir(), time.Now().UTC().Format(backupName)+".zip")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	z := zip.NewWriter(f)
	err = writeExportJSON(z, a.snapshot())
	if e := z.Close(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	if l := a.backups(); len(l) > keepBackups {
		for _, p := range l[:len(l)-keepBackups] {
			os.Remove(p)
		}
	}
	return path, nil
}

// apply saves both parts of an import or, if one fails, neither; the caller holds a.mu.
func (a *App) apply(sets []OwnedSet, lib exportedLibrary) error {
	old := exportedLibrary{a.lib.Group, a.lib.Names, a.lib.Different}
	put := func(x exportedLibrary) error {
		return a.lib.edit(func(l *Library) { l.Group, l.Names, l.Different = x.Group, x.Names, x.Different })
	}
	if err := put(lib); err != nil {
		return err
	}
	if err := a.coll.commit(sets); err != nil {
		put(old)
		return err
	}
	a.owned = buildOwned(a.cat, a.coll.Sets)
	return nil
}

func (a *App) savePictures(z *zip.Reader) {
	os.MkdirAll(a.pictureDir(), 0o755)
	for _, f := range z.File {
		m := rePicture.FindStringSubmatch(f.Name)
		if m == nil || f.UncompressedSize64 > maxPicture {
			continue
		}
		r, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(r, maxPicture))
		r.Close()
		if err == nil && isPicture(b) {
			os.WriteFile(filepath.Join(a.pictureDir(), m[1]), b, 0o644)
		}
	}
}

// hImport reads an exported file. mode=check only describes it, add keeps
// everything the user has, and replace makes this app match the file.
func (a *App) hImport(w http.ResponseWriter, r *http.Request, c *Catalog, _ *Owned) {
	mode := r.URL.Query().Get("mode")
	if mode != "check" && mode != "add" && mode != "replace" {
		fail(w, 400, "Invalid request.")
		return
	}
	f, err := os.CreateTemp(a.cacheDir, "import-*")
	if err != nil {
		fail(w, 500, "The file could not be read: "+err.Error())
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxImport))
	if err != nil {
		fail(w, 400, "The file could not be read: "+err.Error())
		return
	}
	z, err := zip.NewReader(f, n)
	if err != nil {
		fail(w, 400, sentence(errNotExport.Error()))
		return
	}
	e, err := readExport(z)
	if err != nil {
		fail(w, 400, sentence(err.Error()))
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	have := map[string]bool{}
	for _, s := range a.coll.Sets {
		have[s.Num] = true
	}
	copies, fresh, unknown := 0, 0, 0
	for _, s := range e.Sets {
		copies += s.Qty
		if !have[s.Num] {
			fresh++
		}
		if c.Sets[s.Num] == nil {
			unknown++
		}
	}
	chars := map[string]bool{}
	for _, id := range e.Characters.Group {
		chars[id] = true
	}
	for id := range e.Characters.Names {
		chars[id] = true
	}
	if mode == "check" {
		pics := 0
		for _, f := range z.File {
			if rePicture.MatchString(f.Name) {
				pics++
			}
		}
		reply(w, obj{"exported": e.Exported, "sets": len(e.Sets), "copies": copies, "new": fresh, "unknown": unknown,
			"characters": len(chars), "pictures": pics, "have": len(a.coll.Sets)})
		return
	}

	bad := func(err error) { fail(w, 500, "Nothing was imported: "+err.Error()) }
	before := a.owned
	undo, err := a.backup()
	if err != nil {
		bad(err)
		return
	}
	newFigs := []string{}
	if mode == "replace" {
		err = a.apply(e.Sets, e.Characters)
	} else {
		var sets []OwnedSet
		l := &Library{Group: map[string]string{}, Names: map[string]string{}, Different: slices.Clone(a.lib.Different)}
		for k, v := range a.lib.Group {
			l.Group[k] = v
		}
		for k, v := range a.lib.Names {
			l.Names[k] = v
		}
		sets, _ = e.addMissing(a.coll.clone(), l)
		err = a.apply(sets, exportedLibrary{l.Group, l.Names, l.Different})
	}
	if err != nil {
		os.Remove(undo)
		bad(err)
		return
	}
	for f := range a.owned.Figs {
		if _, had := before.Figs[f]; !had {
			newFigs = append(newFigs, f)
		}
	}
	if a.offline { // elsewhere pictures come from the internet
		a.savePictures(z)
	}
	reply(w, obj{"sets": len(a.coll.Sets), "new": fresh, "newFigs": newFigs})
}

// hUndoImport brings back the list from before the last import.
func (a *App) hUndoImport(w http.ResponseWriter, r *http.Request, c *Catalog, _ *Owned) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.backups()
	if len(l) == 0 {
		fail(w, 404, "There is no import to undo.")
		return
	}
	last := l[len(l)-1]
	z, err := zip.OpenReader(last)
	if err != nil {
		fail(w, 500, "The saved list could not be read: "+err.Error())
		return
	}
	defer z.Close()
	e, err := readExport(&z.Reader)
	if err == nil {
		err = a.apply(e.Sets, e.Characters)
	}
	if err != nil {
		fail(w, 500, "The import could not be undone: "+err.Error())
		return
	}
	z.Close()
	os.Remove(last)
	reply(w, obj{"sets": len(a.coll.Sets)})
}
