package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBrickLinkURL = "https://api.bricklink.com/api/store/v1"
	// BrickLink's API terms do not allow showing older prices than this.
	priceMaxAge = 6 * time.Hour
)

// BrickLinkKeys are the user's own API credentials.
type BrickLinkKeys struct {
	ConsumerKey    string `json:"consumerKey"`
	ConsumerSecret string `json:"consumerSecret"`
	Token          string `json:"token"`
	TokenSecret    string `json:"tokenSecret"`
}

func (k BrickLinkKeys) complete() bool {
	return k.ConsumerKey != "" && k.ConsumerSecret != "" && k.Token != "" && k.TokenSecret != ""
}

// Price is the lowest used price in the US. Zero means none is for sale there.
type Price struct {
	Low float64   `json:"low"`
	At  time.Time `json:"at"`
}

func (p Price) fresh() bool { return !p.At.IsZero() && time.Since(p.At) < priceMaxAge }

type Prices struct {
	mu          sync.Mutex
	path        string
	list        map[string]Price // by BrickLink number
	running     bool
	done, total int
	err         string
	failed      time.Time
}

func openPrices(dir string) *Prices {
	p := &Prices{path: filepath.Join(dir, "prices.json"), list: map[string]Price{}}
	if readJSON(p.path, &p.list) != nil || p.list == nil {
		p.list = map[string]Price{}
	}
	return p
}

func (p *Prices) get(bl string) (Price, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.list[bl]
	return x, x.fresh()
}

// brickLinkNumber is the number BrickLink sells a set under, or "" when it is
// not known. BrickLink numbers a minifigure series differently: 8803-1 is the
// random bag and 8803-2 the complete series there.
func (c *Catalog) brickLinkNumber(num string) string {
	if alt := c.altNum[num]; alt != "" {
		return alt
	}
	s, i := c.Sets[num], strings.LastIndexByte(num, '-')
	if s == nil || i < 0 {
		return num
	}
	if num[i:] == "-0" {
		return num[:i] + "-1"
	}
	if c.series[num[:i]] {
		if n := strings.ToLower(s.Name); strings.Contains(n, "all sets") || strings.HasSuffix(n, "- complete") {
			return num[:i] + "-2"
		}
		return ""
	}
	return num
}

// oauthHeader signs a GET request with OAuth 1.0a (HMAC-SHA1).
func oauthHeader(k BrickLinkKeys, base string, query url.Values, nonce, stamp string) string {
	esc := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	auth := map[string]string{
		"oauth_consumer_key": k.ConsumerKey, "oauth_token": k.Token, "oauth_signature_method": "HMAC-SHA1",
		"oauth_timestamp": stamp, "oauth_nonce": nonce, "oauth_version": "1.0",
	}
	var pairs, head []string
	for a, v := range auth {
		pairs = append(pairs, esc(a)+"="+esc(v))
		head = append(head, a+`="`+esc(v)+`"`)
	}
	for a, vs := range query {
		for _, v := range vs {
			pairs = append(pairs, esc(a)+"="+esc(v))
		}
	}
	sort.Strings(pairs)
	sort.Strings(head)
	m := hmac.New(sha1.New, []byte(esc(k.ConsumerSecret)+"&"+esc(k.TokenSecret)))
	m.Write([]byte("GET&" + esc(base) + "&" + esc(strings.Join(pairs, "&"))))
	return "OAuth " + strings.Join(head, ", ") + `, oauth_signature="` + esc(base64.StdEncoding.EncodeToString(m.Sum(nil))) + `"`
}

// fetchPrice asks for the used copies that US stores have for sale now.
func fetchPrice(ctx context.Context, api string, k BrickLinkKeys, bl string) (Price, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	base := api + "/items/SET/" + url.PathEscape(bl) + "/price"
	q := url.Values{"guide_type": {"stock"}, "new_or_used": {"U"}, "country_code": {"US"}, "currency_code": {"USD"}}
	nonce := make([]byte, 12)
	rand.Read(nonce)
	res, err := httpGet(ctx, base+"?"+q.Encode(), map[string]string{
		"Authorization": oauthHeader(k, base, q, hex.EncodeToString(nonce), strconv.FormatInt(time.Now().Unix(), 10))})
	if err != nil {
		return Price{}, errors.New("BrickLink could not be reached. Check your internet connection")
	}
	defer res.Body.Close()
	var out struct {
		Meta struct {
			Code                 int
			Message, Description string
		}
		Data struct {
			Condition string `json:"new_or_used"`
			Currency  string `json:"currency_code"`
			Min       string `json:"min_price"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&out); err != nil {
		return Price{}, fmt.Errorf("BrickLink sent an answer that could not be read (status %d)", res.StatusCode)
	}
	// Errors arrive in the body, usually with HTTP status 200.
	switch why := out.Meta.Message + " " + out.Meta.Description; {
	case out.Meta.Code == http.StatusNotFound:
		return Price{At: time.Now()}, nil // not sold there as a set
	case strings.Contains(why, "_IP_"):
		return Price{}, errors.New("BrickLink does not accept this token from your current internet address. Register the new address on BrickLink and save the new token in Settings")
	case out.Meta.Code == http.StatusUnauthorized:
		return Price{}, errors.New("BrickLink did not accept the keys. Check them in Settings (" + strings.TrimSpace(out.Meta.Description) + ")")
	case out.Meta.Code != http.StatusOK:
		return Price{}, fmt.Errorf("BrickLink answered with an error: %s (%d)", strings.TrimSpace(out.Meta.Description), out.Meta.Code)
	}
	low, err := strconv.ParseFloat(out.Data.Min, 64)
	if err != nil || out.Data.Currency != "USD" || out.Data.Condition != "U" {
		return Price{}, errors.New("BrickLink's price answer was not in the expected form")
	}
	return Price{Low: low, At: time.Now()}, nil
}

// refresh fetches the prices that are missing or too old, in the background.
// The first error stops it: a bad key or lost connection affects every set.
func (p *Prices) refresh(api string, k BrickLinkKeys, nums []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running || time.Since(p.failed) < time.Minute {
		return
	}
	var need []string
	seen := map[string]bool{"": true}
	for _, n := range nums {
		if !seen[n] && !p.list[n].fresh() {
			need = append(need, n)
		}
		seen[n] = true
	}
	if len(need) == 0 {
		return
	}
	p.running, p.done, p.total, p.err = true, 0, len(need), ""
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		work := make(chan string, len(need))
		for _, n := range need {
			work <- n
		}
		close(work)
		var wg sync.WaitGroup
		for range min(4, len(need)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := range work {
					if ctx.Err() != nil {
						return
					}
					x, err := fetchPrice(ctx, api, k, n)
					p.mu.Lock()
					if err == nil {
						p.list[n] = x
						p.done++
					} else if p.err == "" && ctx.Err() == nil {
						p.err, p.failed = err.Error(), time.Now()
						cancel()
					}
					p.mu.Unlock()
				}
			}()
		}
		wg.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		for n, x := range p.list {
			if !x.fresh() {
				delete(p.list, n)
			}
		}
		writeJSON(p.path, p.list) // only a cache: losing it costs another download
		p.running = false
	}()
}

// retry forgets the last failure, after new keys or when the user asks.
func (p *Prices) retry() {
	p.mu.Lock()
	p.err, p.failed = "", time.Time{}
	p.mu.Unlock()
}

// hValue adds up the lowest price of every owned set. Parts and minifigures are
// not added on top, because a set's price already includes them.
func (a *App) hValue(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	a.mu.RLock()
	keys := a.settings.BrickLink
	a.mu.RUnlock()
	if !keys.complete() {
		reply(w, obj{"needsKeys": true})
		return
	}
	if r.URL.Query().Get("retry") != "" {
		a.prices.retry()
	}
	nums := make([]string, len(o.Sets))
	for i, s := range o.Sets {
		nums[i] = c.brickLinkNumber(s.Num)
	}
	a.prices.refresh(a.brickLinkURL, keys, nums)

	value, priced, pending, none := 0.0, 0, 0, []obj{}
	for i, s := range o.Sets {
		x, ok := a.prices.get(nums[i])
		switch {
		case ok && x.Low > 0:
			value += x.Low * float64(s.Qty)
			priced++
		case ok || nums[i] == "":
			none = append(none, c.setJSON(s.Num))
		default:
			pending++
		}
	}
	a.prices.mu.Lock()
	defer a.prices.mu.Unlock()
	reply(w, obj{"value": value, "priced": priced, "pending": pending, "none": none, "running": a.prices.running,
		"done": a.prices.done, "total": a.prices.total, "error": a.prices.err})
}

func (a *App) hSaveBrickLink(w http.ResponseWriter, r *http.Request) {
	var k BrickLinkKeys
	if !body(w, r, &k) {
		return
	}
	for _, s := range []*string{&k.ConsumerKey, &k.ConsumerSecret, &k.Token, &k.TokenSecret} {
		*s = strings.TrimSpace(*s)
	}
	if k != (BrickLinkKeys{}) {
		if !k.complete() {
			fail(w, 400, "Enter all four BrickLink values.")
			return
		}
		if _, err := fetchPrice(r.Context(), a.brickLinkURL, k, "10497-1"); err != nil {
			fail(w, http.StatusBadGateway, err.Error()+".")
			return
		}
	}
	if err := a.saveSettings(func(s *Settings) { s.BrickLink = k }); err != nil {
		fail(w, 500, "Settings could not be saved: "+err.Error())
		return
	}
	a.prices.retry()
	reply(w, obj{"ok": true})
}

func (a *App) saveSettings(change func(*Settings)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.settings
	change(&s)
	if err := writeJSON(a.settingsPath(), s); err != nil {
		return err
	}
	a.settings = s
	return nil
}
