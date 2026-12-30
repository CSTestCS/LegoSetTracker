package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const pngHead = "\x89PNG\r\n\x1a\n0000"

func transferApp(t *testing.T, offline bool) (*App, func(method, path string, body []byte) (int, []byte)) {
	t.Helper()
	dir := t.TempDir()
	a, err := newApp(filepath.Join(dir, "data"), filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	a.offline = offline
	a.fetchPic = func(context.Context, string) ([]byte, error) { return nil, errors.New("offline") }
	a.install(fixtureCatalog(t))
	h := a.handler("x")
	return a, func(method, path string, body []byte) (int, []byte) {
		r := httptest.NewRequest(method, "http://x"+path, bytes.NewReader(body))
		r.Header.Set("X-App", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}
}

func exportFile(t *testing.T, e any, extra map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create(exportJSON)
	json.NewEncoder(w).Encode(e)
	for n, s := range extra {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

func TestExportImport(t *testing.T) {
	a, ask := transferApp(t, false)
	ask("POST", "/api/sets", []byte(`{"input":"100 100 200"}`))
	ask("POST", "/api/sets/status", []byte(`{"num":"100-1","copy":1,"status":"incomplete"}`))
	ask("POST", "/api/sets/found", []byte(`{"num":"100-1","copy":1,"items":{"3001|4":3}}`))
	a.mu.Lock()
	a.lib.edit(func(l *Library) {
		l.merge("fig-1", "fig-2")
		l.Names["fig-1"] = "Zoë"
		l.Different = [][2]string{{"fig-1", "fig-3"}}
	})
	a.cat.Sets["100-1"].Img = "https://cdn.rebrickable.com/media/sets/100-1.jpg"
	a.mu.Unlock()
	var asked string
	a.fetchPic = func(_ context.Context, u string) ([]byte, error) { asked = u; return []byte(pngHead), nil }
	code, file := ask("GET", "/export/all?pictures=1", nil)
	if code != 200 || asked != "https://cdn.rebrickable.com/media/thumbs/sets/100-1.jpg/400x400p.jpg" {
		t.Fatal(code, asked)
	}

	// The phone starts empty and must end up the same, pictures included.
	b, ask2 := transferApp(t, true)
	_, info := ask2("POST", "/api/import?mode=check", file)
	if !strings.Contains(string(info), `"copies":3`) || !strings.Contains(string(info), `"pictures":1`) || len(b.coll.Sets) != 0 {
		t.Errorf("check: %s", info)
	}
	if code, r := ask2("POST", "/api/import?mode=replace", file); code != 200 {
		t.Fatal(string(r))
	}
	if !reflect.DeepEqual(a.coll.Sets, b.coll.Sets) || !reflect.DeepEqual(a.lib.Group, b.lib.Group) ||
		!reflect.DeepEqual(a.lib.Names, b.lib.Names) || !reflect.DeepEqual(a.lib.Different, b.lib.Different) {
		t.Errorf("not the same after importing:\n%+v %+v\n%+v %+v", a.coll.Sets, a.lib, b.coll.Sets, b.lib)
	}
	if b.coll.Sets[0].Copies[1].Found["3001|4"] != 3 || len(b.owned.Figs) == 0 {
		t.Error("found pieces or totals are missing")
	}
	if code, p := ask2("GET", "/pic?u=https://cdn.rebrickable.com/media/sets/100-1.jpg", nil); code != 200 || string(p) != pngHead {
		t.Error("picture", code)
	}
	reopened, err := openCollection(b.dataDir)
	if err != nil || !reflect.DeepEqual(reopened.Sets, a.coll.Sets) {
		t.Error("the import was not saved", err)
	}

	// Undo returns to the empty list, once.
	if code, _ := ask2("POST", "/api/import/undo", []byte("{}")); code != 200 || len(b.coll.Sets) != 0 || len(b.lib.Group) != 0 {
		t.Error("undo", code, b.coll.Sets)
	}
	if code, _ := ask2("POST", "/api/import/undo", []byte("{}")); code != 404 {
		t.Error("second undo", code)
	}
}

func TestImportAdd(t *testing.T) {
	a, ask := transferApp(t, false)
	ask("POST", "/api/sets", []byte(`{"input":"200"}`))
	ask("POST", "/api/sets/status", []byte(`{"num":"200-1","copy":0,"status":"complete"}`))
	a.lib.edit(func(l *Library) { l.Different = [][2]string{{"fig-1", "fig-2"}}; l.Names["fig-5"] = "Mine" })
	file := exportFile(t, obj{"app": appName, "format": 1, "sets": []obj{
		{"setNum": "200-1", "quantity": 5}, {"setNum": "100-1", "quantity": 1}, {"setNum": "99999-1", "quantity": 1}},
		"characters": obj{"group": obj{"fig-2": "fig-1", "fig-4": "fig-3", "fig-6": "fig-5"}, "names": obj{"fig-3": "Theirs", "fig-5": "Other"}}}, nil)
	_, info := ask("POST", "/api/import?mode=check", file)
	if !strings.Contains(string(info), `"new":2`) || !strings.Contains(string(info), `"unknown":1`) {
		t.Errorf("check: %s", info)
	}
	code, r := ask("POST", "/api/import?mode=add", file)
	if code != 200 || !strings.Contains(string(r), `"newFigs":["fig-1"]`) {
		t.Fatal(code, string(r))
	}
	if s := a.coll.Sets; len(s) != 3 || s[0].Qty != 1 || s[0].Copies[0].Status != statusComplete {
		t.Errorf("own entry changed: %+v", s)
	}
	if a.lib.char("fig-2") == a.lib.char("fig-1") || a.lib.char("fig-4") != "fig-3" || a.lib.Names["fig-5"] != "Mine" || a.lib.Names["fig-3"] != "Theirs" {
		t.Errorf("library: %+v", a.lib)
	}
	// A set this catalogue does not know must not break any page.
	for _, p := range []string{"/api/collection", "/api/parts", "/api/characters", "/export/sets.csv", "/export/all", "/api/settings"} {
		if code, r := ask("GET", p, nil); code != 200 {
			t.Error(p, code, string(r))
		}
	}
}

func TestImportRefusesBadFiles(t *testing.T) {
	a, ask := transferApp(t, false)
	ask("POST", "/api/sets", []byte(`{"input":"200"}`))
	set := func(n string, q int) []obj { return []obj{{"setNum": n, "quantity": q}} }
	for name, f := range map[string][]byte{
		"text":      []byte("hello"),
		"other zip": func() []byte { var b bytes.Buffer; z := zip.NewWriter(&b); z.Create("x"); z.Close(); return b.Bytes() }(),
		"other app": exportFile(t, obj{"app": "Other"}, nil),
		"newer":     exportFile(t, obj{"app": appName, "format": 2}, nil),
		"script":    exportFile(t, obj{"app": appName, "format": 1, "sets": set("<b>", 1)}, nil),
		"negative":  exportFile(t, obj{"app": appName, "format": 1, "sets": set("100-1", -1)}, nil),
		"huge":      exportFile(t, obj{"app": appName, "format": 1, "sets": set("100-1", 1e9)}, nil),
		"twice":     exportFile(t, obj{"app": appName, "format": 1, "sets": append(set("100-1", 1), set("100-1", 1)...)}, nil),
	} {
		for _, mode := range []string{"check", "replace"} {
			if code, r := ask("POST", "/api/import?mode="+mode, f); code != 400 || !strings.Contains(string(r), "error") {
				t.Errorf("%s: %d %s", name, code, r)
			}
		}
	}
	if len(a.coll.Sets) != 1 || len(a.backups()) != 0 {
		t.Error("a refused file changed something")
	}
	if l, _ := filepath.Glob(filepath.Join(a.cacheDir, "import-*")); len(l) != 0 {
		t.Error("temporary files left", l)
	}
	// Names outside pictures/ are never written.
	b, ask2 := transferApp(t, true)
	ask2("POST", "/api/import?mode=replace", exportFile(t, obj{"app": appName, "format": 1}, map[string]string{"pictures/../../evil": pngHead, "pictures/" + pictureName("u"): "<html>"}))
	if l, _ := os.ReadDir(b.pictureDir()); len(l) != 0 {
		t.Error("wrote", l)
	}
}

func TestLibraryClean(t *testing.T) {
	x := exportedLibrary{Group: map[string]string{"a": "b", "b": "a", "c": "x", "d": "x", "<": "a"}, Names: map[string]string{"x": " X ", "b": ""},
		Different: [][2]string{{"a", "b"}, {"a", "c"}}}.clean()
	l := &Library{Group: x.Group, Names: x.Names}
	if l.char("a") != l.char("b") || l.char("c") != l.char("d") || l.char("a") == l.char("c") || l.Names[l.char("c")] != "X" || len(x.Different) != 1 {
		t.Errorf("%+v", x)
	}
	for f, id := range x.Group {
		if l.char(id) != id {
			t.Errorf("%s points to %s, which is not a character", f, id)
		}
	}
}

func TestOfflineRefusesNetwork(t *testing.T) {
	_, ask := transferApp(t, true)
	for _, p := range []string{"/api/value", "/api/set/instructions?num=100-1", "/api/set/alternates?num=100-1"} {
		if code, _ := ask("GET", p, nil); code != http.StatusServiceUnavailable {
			t.Error(p, code)
		}
	}
	if code, _ := ask("POST", "/api/pdf", []byte(`{}`)); code != http.StatusServiceUnavailable {
		t.Error("pdf", code)
	}
}

func TestPackedCatalog(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for n, s := range fixture {
		os.WriteFile(filepath.Join(dir, n+".csv.gz"), gz(s), 0o644)
	}
	if err := packCatalog(dir, out); err != nil {
		t.Fatal(err)
	}
	want, _ := loadCatalog(os.DirFS(dir))
	got, err := loadCatalog(os.DirFS(out))
	if err != nil {
		t.Fatal(err)
	}
	for i := range want.Combos {
		want.Combos[i].Img = "" // the phone has no pictures of parts
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("packed catalogue differs:\n%+v\n%+v", want, got)
	}
	b, _ := os.ReadFile(filepath.Join(out, packedInventory))
	for n := range b { // damage must be noticed, never crash
		os.WriteFile(filepath.Join(out, packedInventory), b[:n], 0o644)
		if _, err := loadCatalog(os.DirFS(out)); err == nil {
			t.Fatal("accepted a file cut off at", n)
		}
	}
}
