package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOwlIDs(t *testing.T) {
	c := fixtureCatalog(t)
	c.altNum["100-1"] = "col99-1" // the fixture's set 100-1 holds one figure
	var got []string
	for _, x := range c.owlIDs("100-1") {
		got = append(got, x.itemType+" "+x.idType+" "+x.id)
	}
	want := "Set rebrickable_id 100-1,Set set_number 100-1,Set bl_item_no col99-1,Minifigure rebrickable_id fig-1,Gear set_number 100-1"
	if strings.Join(got, ",") != want {
		t.Error(got)
	}
}

func TestValue(t *testing.T) {
	var mu sync.Mutex
	calls, answer, status := 0, "", 200
	set := func(a string, s int) { mu.Lock(); answer, status = a, s; mu.Unlock() }
	lot := func(con, price, currency string, open bool) string {
		b, _ := json.Marshal(map[string]any{"con": con, "price": price, "base_currency": currency, "open": open})
		return string(b)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/rates" {
			w.Write([]byte(`<Cube currency='USD' rate='1.5'/><Cube currency='GBP' rate='0.75'/>`))
			return
		}
		calls++
		if r.Header.Get("Authorization") != "Bearer k" || r.Header.Get("User-Agent") != brickOwlAgent {
			t.Errorf("headers: %v", r.Header)
		}
		if answer != "" {
			w.WriteHeader(status)
			w.Write([]byte(answer))
			return
		}
		q := r.URL.Query()
		if r.URL.Path == "/catalog/id_lookup" {
			item := map[string]string{"100-1 rebrickable_id": "b100", "200-1 set_number": "b200", "300-1 rebrickable_id": "b300", "10497-1 set_number": "b1"}[q.Get("id")+" "+q.Get("id_type")]
			if q.Get("type") != "Set" || item == "" {
				w.Write([]byte(`{"boids":[]}`))
				return
			}
			w.Write([]byte(`{"boids":["` + item + `"]}`))
			return
		}
		if q.Get("country") != "US" {
			t.Errorf("wrong question: %s", r.URL)
		}
		switch q.Get("boid") + q.Get("store_country") {
		case "b100US": // new, incomplete and closed offers are cheaper, and must not count
			w.Write([]byte(`{"1":` + lot("usedg", "10.25", "USD", true) + `,"2":` + lot("usedc", "12", "USD", true) + `,"3":` + lot("new", "1", "USD", true) +
				`,"4":` + lot("usedi", "2", "USD", true) + `,"5":` + lot("usedc", "3", "USD", false) + `}`))
		case "b200": // 3 pounds are 6 dollars at these rates, 5 euros are 7.50
			w.Write([]byte(`{"1":` + lot("usedc", "5", "EUR", true) + `,"2":` + lot("usedn", "3", "GBP", true) + `,"3":` + lot("usedc", "1", "XXX", true) + `}`))
		case "b300US":
			w.Write([]byte(`{"1":` + lot("usedi", "4", "USD", true) + `}`))
		default:
			w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()
	app, err := newApp(filepath.Join(t.TempDir(), "d"), filepath.Join(t.TempDir(), "c"))
	if err != nil {
		t.Fatal(err)
	}
	app.brickOwlURL, app.ratesURL = srv.URL, srv.URL+"/rates"
	app.settings.RebrickableKey = "keep"
	app.install(fixtureCatalog(t))
	h := app.handler("app")
	call := func(method, path, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "app"
		r.Header.Set("X-App", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	settled := func(path string) map[string]any {
		call("GET", path, "")
		for range 600 {
			if _, m := call("GET", "/api/value", ""); m["running"] != true {
				return m
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("prices never finished")
		return nil
	}
	near := func(v any, want float64) bool { return math.Abs(v.(float64)-want) < 1e-9 }

	call("POST", "/api/sets", `{"input":"100 100 200 300 10-1"}`)
	if _, m := call("GET", "/api/value", ""); m["needsKey"] != true || calls != 0 {
		t.Fatalf("without a key nothing may be asked: %v", m)
	}
	for _, x := range [][2]string{{`{"error":"Invalid key"}`, "did not accept"}, {`{"error":"Access Denied"}`, "catalog access"}, {`<html>`, "expected form"}} {
		set(x[0], 200)
		if code, m := call("POST", "/api/settings/brickowl", `{"key":"k"}`); code != 502 || !strings.Contains(m["error"].(string), x[1]) || app.settings.BrickOwlKey != "" {
			t.Errorf("%s: %d %v", x[0], code, m)
		}
	}
	set("", 200)
	if code, m := call("POST", "/api/settings/brickowl", `{"key":" k "}`); code != 200 {
		t.Fatal(m)
	}
	var saved Settings
	if readJSON(app.settingsPath(), &saved); saved.RebrickableKey != "keep" || saved.BrickOwlKey != "k" {
		t.Errorf("settings: %+v", saved)
	}
	m := settled("/api/value")
	n := func(k string) int { return len(m[k].([]any)) }
	// 2 × 10.25 in the US, 6 converted from pounds, 4 incomplete, and one Brick Owl does not have.
	if !near(m["value"], 30.5) || m["us"] != 1.0 || n("world") != 1 || n("incomplete") != 1 || n("none") != 1 || m["pending"] != 0.0 || m["error"] != "" {
		t.Errorf("%v", m)
	}
	before := calls
	if settled("/api/value"); calls != before {
		t.Error("fresh prices were asked for again")
	}
	if p := openPrices(app.cacheDir); len(p.list) != 4 || p.items["200-1"].ID != "b200" {
		t.Errorf("saved prices: %+v", p.list)
	}

	// An old price is replaced; an error is reported instead of a low total.
	old := app.prices.list["100-1"]
	old.At = time.Now().Add(-priceMaxAge)
	app.prices.list["100-1"] = old
	set(`{"error":"Too many"}`, 429)
	if m := settled("/api/value"); !near(m["value"], 10) || m["pending"] != 1.0 || !strings.Contains(m["error"].(string), "limit") {
		t.Errorf("%v", m)
	}
	set("", 200)
	before = calls
	if m := settled("/api/value?retry=1"); !near(m["value"], 30.5) || m["error"] != "" {
		t.Errorf("after retry: %v", m)
	}
	if calls != before+1 {
		t.Errorf("a known item needs one request, not %d", calls-before)
	}
}
