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
	"strconv"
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
	c, err := loadCatalog(os.DirFS(dir))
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

func TestCollectibles(t *testing.T) {
	c := &Catalog{Sets: map[string]*Set{}, variants: map[string][]string{},
		Themes: map[int][2]string{3: {"Series 3 Minifigures", ""}, 10: {"Series 10 Minifigures", ""}, 9: {"Other", ""}}}
	add := func(base string, n, theme int, name string) {
		num := base + "-" + strconv.Itoa(n)
		c.Sets[num] = &Set{Num: num, Name: name, Theme: theme}
		c.SetOrder = append(c.SetOrder, num)
		c.variants[base] = append(c.variants[base], num)
	}
	for base, theme := range map[string]int{"8803": 3, "71001": 10, "71022": 9} {
		add(base, 0, theme, "Series - Random Bag")
		for i := 1; i <= 16; i++ {
			add(base, i, theme, "Figure")
		}
		add(base, 17, theme, "Series - Complete - All Sets")
	}
	add("71001", 19, 10, "Mr. Gold")
	add("4600000", 1, 3, "Series 3 box")
	c.loadCollectibles()
	for in, want := range map[string]string{"col03-12": "8803-12", "COL3-012": "8803-12", "8803-12": "8803-12", "col10-17": "71001-19",
		"colhp-1": "71022-1", "col03-17": "", "col03-0": "", "col99-1": "", "col03-": ""} {
		if got, _ := c.resolve(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	if n, opts := c.resolve("col03"); n != "" || len(opts) != 16 {
		t.Errorf("a series alone should offer its 16 figures, got %q %v", n, opts)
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
	if _, err := loadCatalog(app.catalogFS()); err != nil {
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

func TestFigNameAndFace(t *testing.T) {
	for in, want := range map[string]string{
		"Luke Skywalker, Black Robes": "Luke Skywalker", "Zane with Hair (Day of the Departed)": "Zane",
		"Spider-Man in Black Symbiote Costume": "Spider-Man", "Man, Blue Jacket": "", "White Torso, Blue Legs": "", "BB-8": "BB-8",
	} {
		if got := figName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	a := faceKey(&Part{Cat: 59, Name: "Minifig Head Standard Grin Print [Solid Stud]"})
	b := faceKey(&Part{Cat: 59, Name: "Minifig Head Standard Grin Print [Hollow Stud]"})
	if a == "" || a != b || faceKey(&Part{Cat: 59, Name: "Minifig Head [Plain] [Hollow Stud]"}) != "" || faceKey(&Part{Cat: 11, Name: "Brick"}) != "" {
		t.Errorf("%q %q", a, b)
	}
}

// libraryFixture owns three sets: 1 = Luke + Leia, 2 = another Luke + Guard,
// 3 = Clone whose face is Luke's. Leia and the Guard share a common face.
func libraryFixture(t *testing.T) (*Catalog, *Owned, *Library) {
	t.Helper()
	fig := func(name string, faces ...string) figTraits {
		m := map[string]int32{}
		for _, f := range faces {
			m[f] = 0
		}
		return figTraits{name, m}
	}
	c := &Catalog{traits: map[string]figTraits{"luke1": fig("luke", "L"), "luke2": fig("luke", "L2"), "leia": fig("leia", "grin"),
		"guard": fig("guard", "grin"), "clone": fig("clone", "L")}, faceUses: map[string]int{"L": 2, "L2": 1, "grin": 500}}
	in := func(s int) []SetUse { return []SetUse{{Set: s}} }
	o := &Owned{Figs: map[string][]SetUse{"luke1": in(0), "leia": in(0), "luke2": in(1), "guard": in(1), "clone": in(2)}}
	l, err := openLibrary(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return c, o, l
}

func pairs(ms []Match) string {
	s := []string{}
	for _, m := range ms {
		s = append(s, m.A+"="+m.B)
	}
	return strings.Join(s, " ")
}

func TestLibraryMatches(t *testing.T) {
	c, o, l := libraryFixture(t)
	added := []string{"guard", "luke2"} // set 2 was just added
	if got := pairs(l.matches(c, o, added)); got != "luke2=luke1 guard=leia" {
		t.Fatalf("best match first, one per pair: %s", got)
	}
	l.edit(func(l *Library) { l.merge("luke1", "luke2") })
	if got := pairs(l.matches(c, o, added)); got != "guard=leia luke2=luke1" && got != "guard=leia" {
		t.Errorf("after yes: %s", got)
	}
	// "No" for one Luke holds for the whole character.
	l.edit(func(l *Library) {
		l.Different = append(l.Different, [2]string{"clone", "luke2"}, [2]string{"guard", "leia"})
	})
	if got := pairs(l.matches(c, o, nil)); got != "" {
		t.Errorf("everything is answered: %s", got)
	}
	l2, err := openLibrary(filepath.Dir(l.path))
	if err != nil || l2.char("luke2") != "luke1" || len(l2.Different) != 2 {
		t.Fatalf("not saved: %v %+v", err, l2)
	}
	// Separating the figure that serves as the id keeps the rest together.
	l.edit(func(l *Library) { l.merge("luke1", "leia"); l.Names["luke1"] = "Twins"; l.separate("luke1") })
	if l.char("luke1") != "luke1" || l.char("luke2") != l.char("leia") || l.Names[l.char("leia")] != "Twins" {
		t.Errorf("separate: %+v", l)
	}
	if got := pairs(l.matches(c, o, []string{"luke1"})); strings.Contains(got, "luke2") {
		t.Errorf("a separated figure is asked about again: %s", got)
	}
	// Figures that arrive in one box are not compared with each other.
	o.Figs["guard"] = o.Figs["leia"]
	if got := pairs(l.matches(c, o, []string{"guard", "leia"})); strings.Contains(got, "guard=leia") || strings.Contains(got, "leia=guard") {
		t.Errorf("same box: %s", got)
	}
}

func TestAttachPDF(t *testing.T) {
	app, err := newApp(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app.install(fixtureCatalog(t))
	h := app.handler("app")
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "app"
		r.Header.Set("X-App", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const u = "/api/set/pdfs?num=100-1&kind=main&title=Scan"
	if w := call("POST", u, "<html>not a pdf"); w.Code != 400 {
		t.Errorf("non-PDF: %d", w.Code)
	}
	var at Attachment
	json.Unmarshal(call("POST", u, "%PDF-1.4 hello").Body.Bytes(), &at)
	if w := call("GET", "/pdf/attached/"+at.ID, ""); w.Code != 200 || w.Body.String() != "%PDF-1.4 hello" || w.Header().Get("Content-Type") != "application/pdf" {
		t.Errorf("open: %d %q", w.Code, w.Body)
	}
	if b := call("GET", "/api/set/pdfs?num=200-1", "").Body.String(); strings.TrimSpace(b) != "[]" {
		t.Errorf("other set: %s", b)
	}
	call("POST", "/api/set/pdfs/remove", `{"id":"`+at.ID+`"}`)
	if b := call("GET", "/api/set/pdfs?num=100-1", "").Body.String(); strings.TrimSpace(b) != "[]" {
		t.Errorf("removed: %s", b)
	}
	if e, _ := filepath.Glob(filepath.Join(app.attachDir(), "*.pdf")); len(e) != 0 {
		t.Errorf("left behind: %v", e)
	}
	// Adding a set reports its figures as new only the first time.
	add := `{"input":"100-1"}`
	if b := call("POST", "/api/sets", add).Body.String(); !strings.Contains(b, `"newFigs":["fig-1"]`) {
		t.Errorf("first: %s", b)
	}
	if b := call("POST", "/api/sets", add).Body.String(); !strings.Contains(b, `"newFigs":[]`) {
		t.Errorf("second: %s", b)
	}
}
