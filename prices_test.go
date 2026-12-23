package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The example from the OAuth Core 1.0 specification, appendix A.
func TestOAuthSignature(t *testing.T) {
	k := BrickLinkKeys{"dpf43f3p2l4k3l03", "kd94hf93k423kf44", "nnch734d00sl2jdk", "pfkkdhi9sl3r4s00"}
	h := oauthHeader(k, "http://photos.example.net/photos", url.Values{"file": {"vacation.jpg"}, "size": {"original"}}, "kllo9940pd9333jh", "1191242096")
	if !strings.Contains(h, `oauth_signature="tR3%2BTy81lMeYAr%2FFid0kMTYa%2FWM%3D"`) {
		t.Error(h)
	}
}

func TestBrickLinkNumber(t *testing.T) {
	c := &Catalog{Sets: map[string]*Set{}, altNum: map[string]string{"8803-12": "col03-12"}, series: map[string]bool{"8803": true}}
	for n, name := range map[string]string{"8803-0": "Random Bag", "8803-12": "Gorilla Suit Guy", "8803-17": "Series 3 - Complete - All Sets", "71045-14": "x", "8803-18": "Sealed Box", "10497-1": "Galaxy Explorer"} {
		c.Sets[n] = &Set{Num: n, Name: name}
	}
	for in, want := range map[string]string{"8803-0": "8803-1", "8803-12": "col03-12", "8803-17": "8803-2", "8803-18": "", "10497-1": "10497-1"} {
		if got := c.brickLinkNumber(in); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

func TestValue(t *testing.T) {
	var mu sync.Mutex
	calls, meta := 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		q := r.URL.Query()
		if q.Get("guide_type") != "stock" || q.Get("new_or_used") != "U" || q.Get("country_code") != "US" || q.Get("currency_code") != "USD" {
			t.Errorf("wrong question: %s", r.URL)
		}
		if meta != "" {
			w.Write([]byte(meta))
			return
		}
		price := map[string]string{"/items/SET/100-1/price": "10.2500", "/items/SET/200-1/price": "0.0000", "/items/SET/10497-1/price": "50.0000"}[r.URL.Path]
		if price == "" {
			w.Write([]byte(`{"meta":{"description":"","message":"RESOURCE_NOT_FOUND","code":404}}`))
			return
		}
		w.Write([]byte(`{"meta":{"description":"OK","message":"OK","code":200},"data":{"new_or_used":"U","currency_code":"USD","min_price":"` + price + `","price_detail":[]}}`))
	}))
	defer srv.Close()
	app, err := newApp(filepath.Join(t.TempDir(), "d"), filepath.Join(t.TempDir(), "c"))
	if err != nil {
		t.Fatal(err)
	}
	app.brickLinkURL = srv.URL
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
		for range 300 {
			if _, m := call("GET", path, ""); m["running"] != true {
				return m
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("prices never finished")
		return nil
	}
	call("POST", "/api/sets", `{"input":"100 100 200 10-1"}`)
	if _, m := call("GET", "/api/value", ""); m["needsKeys"] != true || calls != 0 {
		t.Fatalf("without keys nothing may be asked: %v", m)
	}
	keys := `{"consumerKey":"a","consumerSecret":"b","token":"c","tokenSecret":" d "}`
	if code, _ := call("POST", "/api/settings/bricklink", `{"consumerKey":"a"}`); code != 400 {
		t.Error("incomplete keys were accepted")
	}
	meta = `{"meta":{"description":"INVALID KEY","message":"BAD_OAUTH_REQUEST","code":401}}`
	if code, _ := call("POST", "/api/settings/bricklink", keys); code != 502 || app.settings.BrickLink.complete() {
		t.Error("rejected keys were saved")
	}
	meta = ""
	if code, m := call("POST", "/api/settings/bricklink", keys); code != 200 {
		t.Fatal(m)
	}
	var saved Settings
	if readJSON(app.settingsPath(), &saved); saved.RebrickableKey != "keep" || saved.BrickLink.TokenSecret != "d" {
		t.Errorf("settings: %+v", saved)
	}
	call("GET", "/api/value", "")
	m := settled("/api/value")
	if m["value"] != 20.5 || m["priced"] != 1.0 || len(m["none"].([]any)) != 2 || m["pending"] != 0.0 {
		t.Errorf("two copies at 10.25, one not for sale, one unknown: %v", m)
	}
	n := calls
	if settled("/api/value"); calls != n {
		t.Error("fresh prices were asked for again")
	}
	if got := openPrices(app.cacheDir).list; len(got) != 3 {
		t.Errorf("saved prices: %v", got)
	}

	// Old prices are never shown, and an error is reported instead of a low total.
	app.prices.mu.Lock()
	app.prices.list["100-1"] = Price{99, time.Now().Add(-priceMaxAge)}
	app.prices.mu.Unlock()
	meta = `{"meta":{"description":"TOKEN_IP_MISMATCHED: x","message":"BAD_OAUTH_REQUEST","code":401}}`
	call("GET", "/api/value", "")
	if m := settled("/api/value"); m["value"] != 0.0 || m["pending"] != 1.0 || !strings.Contains(m["error"].(string), "internet address") {
		t.Errorf("%v", m)
	}
	meta = ""
	call("GET", "/api/value?retry=1", "")
	if m := settled("/api/value"); m["value"] != 20.5 || m["error"] != "" {
		t.Errorf("after retry: %v", m)
	}
}
