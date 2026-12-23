package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var fixture = map[string]string{
	"themes":          "id,name,parent_id\n1,Space,\n2,Classic,1\n",
	"colors":          "id,name,rgb,is_trans\n0,Black,05131D,False\n4,Red,C91A09,False\n70,Reddish Brown,582A12,False\n36,Trans-Red,C91A09,True\n",
	"part_categories": "id,name\n11,Bricks\n14,Plates\n59,Minifig Heads\n",
	"parts": "part_num,name,part_cat_id,part_material\n3001,Brick 2 x 4,11,Plastic\n3020,Plate 2 x 4,14,Plastic\n" +
		"3004,Brick 1 x 2,11,Plastic\nhead,\"Minifig Head, Smile Print\",59,Plastic\n",
	"elements": "element_id,part_num,color_id,design_id\n300121,3001,4,\n",
	"sets": "set_num,name,year,theme_id,num_parts,img_url\n100-1,Rocket,1980,2,13,\n200-1,Base,1981,1,4,\n" +
		"300-1,Bundle,1982,1,17,\n10-1,Old Ten,1970,1,1,\n10-2,New Ten,1990,1,1,\n",
	"minifigs": "fig_num,name,num_parts,img_url\nfig-1,Astronaut,1,\n",
	// Set 100-1 has an outdated first version that must be ignored.
	"inventories": "id,version,set_num\n1,1,100-1\n2,2,100-1\n3,1,200-1\n4,1,300-1\n5,1,fig-1\n6,1,10-1\n",
	"inventory_parts": "inventory_id,part_num,color_id,quantity,is_spare,img_url\n1,3020,0,99,False,\n" +
		"2,3001,4,10,False,\n2,3001,4,2,True,\n2,3020,0,2,False,\n3,3001,4,3,False,\n3,3001,70,1,False,\n5,head,0,1,False,\n6,3004,36,1,False,\n",
	"inventory_sets":     "inventory_id,set_num,quantity\n4,100-1,1\n4,200-1,1\n",
	"inventory_minifigs": "inventory_id,fig_num,quantity\n2,fig-1,1\n",
}

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func fixtureCatalog(t *testing.T) *Catalog {
	t.Helper()
	dir := t.TempDir()
	for n, s := range fixture {
		if err := os.WriteFile(filepath.Join(dir, n+".csv.gz"), gz(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := loadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseDims(t *testing.T) {
	for _, x := range []struct {
		name string
		cat  int
		want string
	}{
		{"Brick 2 x 4", 11, "2 × 4"},
		{"Brick 4 x 2 x 3 with Print", 11, "2 × 4 × 3"},
		{"Brick Sloped 30° 1 x 1 x 2/3 Double Corner", 3, "1 × 1 × 2/3"},
		{"Windscreen 1 x 4 x 1 1/3 with Bottom Hinge", 47, "1 × 4 × 1 1/3"},
		{"Tile Round 1.5 x 1.5 with Print", 67, "1 1/2 × 1 1/2"},
		{"Technic Axle 16", 46, "16 long"},
		{"Technic Axle 5.5 with Stop", 46, "5 1/2 long"},
		{"Bar 4L", 32, "4 long"},
		{"Wheel 14mm D. x 9.9mm with Centre Groove", 29, "9.9 × 14 mm"},
		{"Tyre 56 x 26 Balloon", 29, "26 × 56 mm"},
		{"Minifig Torso with '2 x 4' Print", 60, ""},
		{"Tile 2 x 2 with '4 x 4' Print", 19, "2 × 2"},
		{"Hat Wide Brim Flat", 65, ""},
	} {
		if got := parseDims(x.name, x.cat).String(); got != x.want {
			t.Errorf("%q: got %q, want %q", x.name, got, x.want)
		}
	}
}

func TestSizeQuery(t *testing.T) {
	brick, tall := parseDims("Brick 2 x 4", 11), parseDims("Brick 2 x 4 x 3", 11)
	plate, slope := parseDims("Plate 2 x 4", 14), parseDims("Brick Sloped 1 x 2 x 1 1/3", 3)
	for _, x := range []struct {
		q, rest string
		d       Dims
		want    bool
	}{
		{"2x4", "", brick, true}, {"4 x 2", "", brick, true}, {"red 2x4 brick", "red brick", brick, true},
		{"2x4x1", "", brick, true}, {"2x4x1", "", tall, false}, {"2x4x1", "", plate, false},
		{"2x4x1/3", "", plate, true}, {"4x*", "", brick, true}, {"6x*", "", brick, false},
		{"1 x 2 x 1 1/3", "", slope, true}, {"2x4", "", slope, false},
	} {
		s, rest := extractSize(x.q)
		if s == nil {
			t.Errorf("%q: no size found", x.q)
			continue
		}
		if got := s.match(x.d); got != x.want || rest != x.rest {
			t.Errorf("%q vs %v: got %v, rest %q", x.q, x.d, got, rest)
		}
	}
	if s, _ := extractSize("fox head"); s != nil {
		t.Error("found a size in plain words")
	}
}

func TestContentsAndRarity(t *testing.T) {
	c := fixtureCatalog(t)
	red := c.comboOf[[2]int32{c.partIdx["3001"], 1}]
	if q := c.contents("100-1").Loose[red]; q.N != 10 || q.Spare != 2 {
		t.Errorf("rocket: %+v", q)
	}
	b := c.contents("300-1")
	if q := b.Loose[red]; q.N != 13 || b.Figs["fig-1"] != 1 {
		t.Errorf("bundle should contain both sets: %+v", b)
	}
	if n := c.Combos[red].NumSets; n != 3 {
		t.Errorf("red 2x4 is in %d sets, want 3", n)
	}
	if n := c.Figs["fig-1"].NumSets; n != 2 {
		t.Errorf("figure is in %d sets, want 2", n)
	}
}

func TestResolve(t *testing.T) {
	c := fixtureCatalog(t)
	for in, want := range map[string]string{"100": "100-1", " #100 ": "100-1", "100-1": "100-1", "10-2": "10-2", "999": "", "../x": ""} {
		if got, _ := c.resolve(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if n, opts := c.resolve("10"); n != "" || len(opts) != 2 {
		t.Errorf("a reused number should offer a choice, got %q %v", n, opts)
	}
}

func TestQueryParts(t *testing.T) {
	c := fixtureCatalog(t)
	o := buildOwned(c, []OwnedSet{{Num: "100-1", Qty: 2}, {Num: "200-1", Qty: 1}})
	names := func(q string) string {
		v, _ := url.ParseQuery(q)
		rows, _, _ := queryParts(c, o, v)
		var s []string
		for _, r := range rows {
			cb := c.Combos[r.combo]
			s = append(s, c.Parts[cb.Part].Num+"/"+c.Colors[cb.Color].Name)
		}
		return strings.Join(s, " ")
	}
	for q, want := range map[string]string{
		"":                      "3001/Red 3001/Reddish Brown head/Black 3020/Black",
		"q=red":                 "3001/Red", // not Reddish Brown
		"q=brick+4x2":           "3001/Red 3001/Reddish Brown",
		"q=head+3":              "",
		"q=300":                 "3001/Red 3001/Reddish Brown",
		"q=2x4&cats=14":         "3020/Black",
		"colors=4,0&sort=qty":   "head/Black 3020/Black 3001/Red",
		"maxSets=2&sort=rarity": "3001/Reddish Brown head/Black 3020/Black",
		"minOwned=2":            "3001/Red",
		"maxH=0.5":              "3020/Black",
		"fig=yes":               "head/Black",
		"printed=no&minL=4&minH=1&desc=1&sort=rarity": "3001/Red 3001/Reddish Brown",
		"scope=all&trans=yes":                         "3004/Trans-Red",
	} {
		if got := names(q); got != want {
			t.Errorf("%q:\n got %s\nwant %s", q, got, want)
		}
	}
	red := c.comboOf[[2]int32{c.partIdx["3001"], 1}]
	if q := o.Total[red]; q.N != 23 || q.Spare != 4 {
		t.Errorf("two rockets and a base: %+v", q)
	}
	v, _ := url.ParseQuery("colors=4")
	if _, colors, cats := queryParts(c, o, v); len(colors) != 3 || len(cats) != 1 {
		t.Errorf("facets: %v %v", colors, cats)
	}
}

func TestCollectionSurvivesDamage(t *testing.T) {
	dir := t.TempDir()
	c, err := openCollection(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"1-1", "2-1", "1-1"} {
		if err := c.add([]string{n}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.setQty("2-1", 0); err != nil {
		t.Fatal(err)
	}
	c, _ = openCollection(dir)
	if len(c.Sets) != 1 || c.Sets[0].Qty != 2 {
		t.Fatalf("got %+v", c.Sets)
	}
	os.WriteFile(filepath.Join(dir, "collection.json"), []byte("{broken"), 0o644)
	if c, err = openCollection(dir); err != nil || len(c.Sets) != 2 {
		t.Fatalf("backup not used: %v %+v", err, c)
	}
}

func TestClassifyExtra(t *testing.T) {
	for u, want := range map[string]string{
		"https://a.lego.com/pdf/31088_X_Whale.pdf":               "alt Whale",
		"https://a.lego.com/pdf/31058_X_31058%204th%20Model.pdf": "alt 4th Model",
		"https://a.lego.com/pdf/10497_01_BI_Build_Alt.pdf":       "alt Alternate build 1",
		"https://a.lego.com/pdf/10281_EN_Info_Booklet.pdf":       "info Information booklet",
	} {
		k, n := classifyExtra(u)
		if k+" "+n != want {
			t.Errorf("%s: %s %s", u, k, n)
		}
	}
}

func TestParseInstructions(t *testing.T) {
	page := `<script id="__NEXT_DATA__" type="application/json">{"a":[{"buildingInstructions":[
	 {"isAdditionalInfoBooklet":false,"pdf":{"pdfUrl":"https://assets.lego.com/1.pdf","coverImage":{"src":"https://x.lego.com/1.png"}}},
	 {"isAdditionalInfoBooklet":true,"pdf":{"pdfUrl":"https://assets.lego.com/5_X_Tiger.pdf"}},
	 {"isAdditionalInfoBooklet":false,"pdf":{"pdfUrl":"https://evil.example/lego.com.pdf"}}]}]}</script>`
	in, err := parseInstructions([]byte(page))
	if err != nil || len(in.Booklets) != 2 || in.Booklets[0].Title != "Booklet 1" || in.Booklets[1].Kind != "alt" {
		t.Fatalf("%v %+v", err, in)
	}
	if _, err := parseInstructions([]byte("<html>redesigned</html>")); err == nil {
		t.Error("a changed page must be an error, not an empty list")
	}
}

func TestAltBuilds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "key good" {
			w.WriteHeader(401)
			return
		}
		next := `"more"`
		if r.URL.Query().Get("page") == "2" {
			next = "null"
		}
		w.Write([]byte(`{"next":` + next + `,"results":[{"set_num":"MOC-1","name":"Shuttle","designer_name":"Ann"}]}`))
	}))
	defer srv.Close()
	if b, err := fetchAltBuilds(context.Background(), srv.URL, "good", "100-1"); err != nil || len(b) != 2 {
		t.Fatalf("%v %v", b, err)
	}
	if _, err := fetchAltBuilds(context.Background(), srv.URL, "bad", "100-1"); err == nil {
		t.Error("a rejected key must be reported")
	}
}

// TestFirstRunAndHTTP covers download, install, update failure and the HTTP API.
func TestFirstRunAndHTTP(t *testing.T) {
	broken := false
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := fixture[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".csv.gz")]
		if !ok || broken {
			w.WriteHeader(500)
			return
		}
		w.Write(gz(s))
	}))
	defer cdn.Close()
	app, err := newApp(filepath.Join(t.TempDir(), "d"), filepath.Join(t.TempDir(), "c"))
	if err != nil {
		t.Fatal(err)
	}
	app.catalogURL = cdn.URL + "/"
	wait := func() {
		for i := 0; app.busy.Load() && i < 500; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}
	app.start()
	wait()
	h := app.handler("app")
	call := func(method, path, body string, hdr bool) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "app"
		if hdr {
			r.Header.Set("X-App", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	if code, _ := call("POST", "/api/sets", `{"input":"100"}`, false); code != 403 {
		t.Errorf("cross-site POST: %d", code)
	}
	r := httptest.NewRequest("GET", "/api/collection", nil)
	r.Host = "evil.example"
	w := httptest.NewRecorder()
	if h.ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("foreign host: %d", w.Code)
	}
	_, m := call("POST", "/api/sets", `{"input":"100, 200 10 nope"}`, true)
	if len(m["added"].([]any)) != 2 || len(m["ambiguous"].([]any)) != 1 || len(m["notFound"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
	_, m = call("GET", "/api/set?num=100-1", "", false)
	for _, x := range m["parts"].([]any) {
		p := x.(map[string]any)
		if p["part"] == "3001" {
			if s := p["shared"].([]any); len(s) != 1 || s[0].([]any)[0] != "200-1" {
				t.Errorf("shared: %v", s)
			}
		}
	}
	if _, m = call("GET", "/api/collection", "", false); m["pieces"].(float64) != 17 {
		t.Errorf("pieces: %v", m["pieces"])
	}
	if code, _ := call("POST", "/api/pdf", `{"url":"https://lego.com.evil.example/a.pdf"}`, true); code != 400 {
		t.Errorf("foreign PDF: %d", code)
	}
	broken = true
	app.update()
	wait()
	if _, m = call("GET", "/api/status", "", false); m["ready"] != true || m["error"] == "" {
		t.Errorf("a failed update must keep the old catalogue: %v", m)
	}
	if _, err := loadCatalog(app.catalogDir()); err != nil {
		t.Error(err)
	}
}

func TestProgress(t *testing.T) {
	c := fixtureCatalog(t)
	dir := t.TempDir()
	// A collection saved by the first release has no statuses.
	os.WriteFile(filepath.Join(dir, "collection.json"), []byte(`{"version":1,"sets":[{"setNum":"100-1","quantity":2,"added":""}]}`), 0o644)
	col, err := openCollection(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cp := col.Sets[0].Copies; len(cp) != 2 || cp[0].Status != statusUnknown {
		t.Fatalf("%+v", cp)
	}
	need := c.required("100-1") // 10 red bricks, 2 plates, 1 head; spares excluded
	if _, n := foundCount(nil, need); n != 13 || need["fig-1|head|0"] != 1 {
		t.Fatalf("%v", need)
	}
	if _, err := col.markFound("100-1", 0, map[string]int{"3001|4": 1}, need); err == nil {
		t.Error("only incomplete sets can be marked")
	}
	col.setStatus("100-1", 0, statusIncomplete)
	before := col.Sets
	st, err := col.markFound("100-1", 0, map[string]int{"3001|4": 99, "3020|0": 2}, need)
	if err != nil || st.Status != statusIncomplete || st.Found["3001|4"] != 10 {
		t.Fatalf("%v %+v", err, st)
	}
	if len(before[0].Copies[0].Found) != 0 {
		t.Error("a published snapshot was modified")
	}
	if _, err := col.markFound("100-1", 0, map[string]int{"nope|1": 1}, need); err == nil {
		t.Error("foreign piece accepted")
	}
	if st, _ = col.markFound("100-1", 0, map[string]int{"fig-1|head|0": 1}, need); st.Status != statusComplete {
		t.Errorf("all found: %+v", st)
	}
	col, _ = openCollection(dir) // everything must survive a restart
	if cp := col.Sets[0].Copies; cp[0].Status != statusComplete || cp[1].Status != statusUnknown {
		t.Errorf("%+v", cp)
	}
	col.setStatus("100-1", 0, statusIncomplete)
	if st, _ = col.markFound("100-1", 0, map[string]int{"3001|4": 9}, need); st.Status != statusIncomplete || st.Found["3020|0"] != 2 {
		t.Errorf("unmarking one: %+v", st)
	}
	if st, _ = col.resetFound("100-1", 0); st.Status != statusIncomplete || len(st.Found) != 0 {
		t.Errorf("reset: %+v", st)
	}
	col.setStatus("100-1", 1, statusComplete)
	col.removeCopy("100-1", 0)
	if s := col.Sets[0]; s.Qty != 1 || s.Copies[0].Status != statusComplete {
		t.Errorf("the wrong copy was removed: %+v", s)
	}
	col.add([]string{"100-1"})
	if s := col.Sets[0]; s.Copies[0].Status != statusComplete || s.Copies[1].Status != statusUnknown {
		t.Errorf("an added copy starts as unknown: %+v", s)
	}
}
