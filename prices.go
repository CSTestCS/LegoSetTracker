package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBrickOwlURL = "https://api.brickowl.com/v1"
	defaultRatesURL    = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"
	brickOwlAgent      = "LegoSetTracker/1.0" // Brick Owl asks each tool to name itself

	priceMaxAge = 12 * time.Hour
	itemMaxAge  = 60 * 24 * time.Hour // a found item number hardly ever changes
	itemRetry   = 7 * 24 * time.Hour  // new sets get added to Brick Owl
)

// Where a price comes from, best first.
const (
	priceUS         = "us"         // complete used copy in a US store
	priceWorld      = "world"      // complete used copy elsewhere that ships to the US
	priceIncomplete = "incomplete" // only incomplete used copies are for sale
)

// Price is the lowest one of its kind in US dollars. Kind is empty when no used
// copy is for sale anywhere.
type Price struct {
	Low  float64   `json:"low"`
	Kind string    `json:"kind"`
	Item string    `json:"item"` // Brick Owl's item number
	At   time.Time `json:"at"`
}

func (p Price) fresh() bool { return !p.At.IsZero() && time.Since(p.At) < priceMaxAge }

type owlItem struct {
	ID string    `json:"id"` // empty when Brick Owl does not have the set
	At time.Time `json:"at"`
}

func (i owlItem) fresh() bool {
	return i.ID != "" && time.Since(i.At) < itemMaxAge || time.Since(i.At) < itemRetry
}

type Prices struct {
	mu          sync.Mutex
	path        string
	list        map[string]Price   // by set number
	items       map[string]owlItem // by set number
	running     bool
	done, total int
	err         string
	failed      time.Time
}

type savedPrices struct {
	Prices map[string]Price   `json:"prices"`
	Items  map[string]owlItem `json:"items"`
}

func openPrices(dir string) *Prices {
	p := &Prices{path: filepath.Join(dir, "brickowl.json"), list: map[string]Price{}, items: map[string]owlItem{}}
	var s savedPrices
	if readJSON(p.path, &s) == nil {
		maps.Copy(p.list, s.Prices)
		maps.Copy(p.items, s.Items)
	}
	return p
}

func (p *Prices) get(num string) (Price, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.list[num]
	return x, x.fresh()
}

/* ---------- Brick Owl ---------- */

type owlClient struct {
	api, ratesURL, key string
	tick               <-chan time.Time // spaces requests out: Brick Owl allows 600 a minute

	once    sync.Once
	rates   map[string]float64 // per euro
	rateErr error
}

func (o *owlClient) get(ctx context.Context, path string, q url.Values, v any) error {
	select {
	case <-o.tick:
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := httpGet(ctx, o.api+path+"?"+q.Encode(), map[string]string{"User-Agent": brickOwlAgent, "Authorization": "Bearer " + o.key})
	if err != nil {
		return errors.New("Brick Owl could not be reached. Check your internet connection")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return errors.New("the connection to Brick Owl was interrupted")
	}
	var e struct {
		Error any `json:"error"`
	}
	json.Unmarshal(b, &e) // a list has no error field
	switch why := fmt.Sprint(e.Error); {
	case why == "Invalid key" || res.StatusCode == http.StatusUnauthorized:
		return errors.New("Brick Owl did not accept the key. Check it in Settings")
	case why == "Access Denied":
		return errors.New("your Brick Owl key may not read the catalog. Create a key with catalog access and save it in Settings")
	case res.StatusCode == http.StatusTooManyRequests:
		return errors.New("Brick Owl's limit of requests is reached. The remaining prices can be fetched later")
	case res.StatusCode == http.StatusNotFound:
		return nil
	case e.Error != nil || res.StatusCode != http.StatusOK:
		return fmt.Errorf("Brick Owl answered with an error (%d %s)", res.StatusCode, strings.TrimPrefix(why, "<nil>"))
	}
	// PHP writes an empty table as [], also where an object is expected.
	if strings.TrimSpace(string(b)) == "[]" {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("Brick Owl's answer was not in the expected form")
	}
	return nil
}

// owlID is one way to ask Brick Owl for an item.
type owlID struct{ id, idType, itemType string }

// owlIDs lists the numbers to try for a set, best first.
func (c *Catalog) owlIDs(num string) []owlID {
	ids := []owlID{{num, "rebrickable_id", "Set"}, {num, "set_number", "Set"}}
	if alt := c.altNum[num]; alt != "" {
		ids = append(ids, owlID{alt, "bl_item_no", "Set"})
		if figs := c.contents(num).Figs; len(figs) == 1 {
			for f := range figs {
				ids = append(ids, owlID{f, "rebrickable_id", "Minifigure"})
			}
		}
	}
	return append(ids, owlID{num, "set_number", "Gear"}) // key chains, books and the like
}

func (o *owlClient) find(ctx context.Context, ids []owlID) (string, error) {
	for _, x := range ids {
		var out struct {
			Boids []string `json:"boids"`
		}
		if err := o.get(ctx, "/catalog/id_lookup", url.Values{"id": {x.id}, "id_type": {x.idType}, "type": {x.itemType}}, &out); err != nil {
			return "", err
		}
		if len(out.Boids) > 0 {
			return out.Boids[0], nil
		}
	}
	return "", nil
}

type owlLot struct {
	Con      string      `json:"con"`
	Price    json.Number `json:"price"` // in the store's own currency
	Currency string      `json:"base_currency"`
	Country  string      `json:"country"`
	Open     *bool       `json:"open"`
}

// lots returns what is for sale now and ships to the US.
func (o *owlClient) lots(ctx context.Context, item string, usOnly bool) ([]owlLot, error) {
	q := url.Values{"boid": {item}, "country": {"US"}, "limit": {"300"}}
	if usOnly {
		q.Set("store_country", "US")
	}
	var raw json.RawMessage
	if err := o.get(ctx, "/catalog/availability", q, &raw); err != nil || raw == nil {
		return nil, err
	}
	var list []owlLot
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	var m map[string]owlLot
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, errors.New("Brick Owl's price answer was not in the expected form")
	}
	return slices.Collect(maps.Values(m)), nil
}

var reRate = regexp.MustCompile(`currency=['"]([A-Z]{3})['"]\s+rate=['"]([0-9.]+)['"]`)

// usd converts an amount with the European Central Bank's daily rates, which
// are only fetched once a price in another currency turns up.
func (o *owlClient) usd(ctx context.Context, amount float64, currency string) (float64, bool, error) {
	if currency == "USD" {
		return amount, true, nil
	}
	o.once.Do(func() {
		o.rateErr = errors.New("the exchange rates could not be loaded")
		res, err := httpGet(ctx, o.ratesURL, nil)
		if err != nil {
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		r := map[string]float64{"EUR": 1}
		for _, m := range reRate.FindAllStringSubmatch(string(b), -1) {
			r[m[1]], _ = strconv.ParseFloat(m[2], 64)
		}
		if r["USD"] > 0 {
			o.rates, o.rateErr = r, nil
		}
	})
	if o.rateErr != nil {
		return 0, false, o.rateErr
	}
	rate := o.rates[currency]
	if rate <= 0 {
		return 0, false, nil
	}
	return amount / rate * o.rates["USD"], true, nil
}

// cheapest finds the lowest used price among lots, split by completeness.
func (o *owlClient) cheapest(ctx context.Context, lots []owlLot) (complete, incomplete float64, err error) {
	for _, l := range lots {
		if !strings.HasPrefix(l.Con, "used") || l.Open != nil && !*l.Open {
			continue
		}
		p, err := l.Price.Float64()
		if err != nil || p <= 0 {
			continue
		}
		p, ok, err := o.usd(ctx, p, l.Currency)
		if err != nil {
			return 0, 0, err
		}
		best := &complete
		if l.Con == "usedi" {
			best = &incomplete
		}
		if ok && (*best == 0 || p < *best) {
			*best = p
		}
	}
	return complete, incomplete, nil
}

func (o *owlClient) price(ctx context.Context, item string) (Price, error) {
	x := Price{Item: item, At: time.Now()}
	if item == "" {
		return x, nil
	}
	var spare float64 // the cheapest incomplete copy, from the US if there is one
	for _, kind := range []string{priceUS, priceWorld} {
		lots, err := o.lots(ctx, item, kind == priceUS)
		if err != nil {
			return Price{}, err
		}
		complete, incomplete, err := o.cheapest(ctx, lots)
		if err != nil {
			return Price{}, err
		}
		if complete > 0 {
			x.Low, x.Kind = complete, kind
			return x, nil
		}
		if spare == 0 {
			spare = incomplete
		}
	}
	if spare > 0 {
		x.Low, x.Kind = spare, priceIncomplete
	}
	return x, nil
}

/* ---------- Keeping prices up to date ---------- */

// refresh fetches the prices that are missing or too old, in the background.
// The first error stops it: a bad key or lost connection affects every set.
func (p *Prices) refresh(o *owlClient, c *Catalog, sets []OwnedSet) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running || time.Since(p.failed) < time.Minute {
		return
	}
	var need []string
	for _, s := range sets {
		if !p.list[s.Num].fresh() {
			need = append(need, s.Num)
		}
	}
	if len(need) == 0 {
		return
	}
	p.running, p.done, p.total, p.err = true, 0, len(need), ""
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		tick := time.NewTicker(o.pace())
		defer tick.Stop()
		o.tick = tick.C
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
					err := p.fetch(ctx, o, c, n)
					p.mu.Lock()
					if err == nil {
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
		maps.DeleteFunc(p.list, func(_ string, x Price) bool { return !x.fresh() })
		writeJSON(p.path, savedPrices{p.list, p.items}) // only a cache: losing it costs another download
		p.running = false
	}()
}

func (p *Prices) fetch(ctx context.Context, o *owlClient, c *Catalog, num string) error {
	p.mu.Lock()
	item := p.items[num]
	p.mu.Unlock()
	if !item.fresh() {
		id, err := o.find(ctx, c.owlIDs(num))
		if err != nil {
			return err
		}
		item = owlItem{id, time.Now()}
	}
	x, err := o.price(ctx, item.ID)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.items[num], p.list[num] = item, x
	p.mu.Unlock()
	return nil
}

// retry forgets the last failure, after a new key or when the user asks.
func (p *Prices) retry() {
	p.mu.Lock()
	p.err, p.failed = "", time.Time{}
	p.mu.Unlock()
}

func (a *App) owl(key string) *owlClient {
	return &owlClient{api: a.brickOwlURL, ratesURL: a.ratesURL, key: key}
}

// pace keeps below 600 requests a minute; a test server has no such limit.
func (o *owlClient) pace() time.Duration {
	if o.api == defaultBrickOwlURL {
		return 110 * time.Millisecond
	}
	return time.Millisecond
}

// hValue adds up the price of every owned set. Parts and minifigures are not
// added on top, because a set's price already includes them.
func (a *App) hValue(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	a.mu.RLock()
	key := a.settings.BrickOwlKey
	a.mu.RUnlock()
	if key == "" {
		reply(w, obj{"needsKey": true})
		return
	}
	if r.URL.Query().Get("retry") != "" {
		a.prices.retry()
	}
	a.prices.refresh(a.owl(key), c, o.Sets)

	value, pending := 0.0, 0
	groups := map[string][]obj{priceUS: {}, priceWorld: {}, priceIncomplete: {}, "": {}}
	for _, s := range o.Sets {
		x, ok := a.prices.get(s.Num)
		if !ok {
			pending++
			continue
		}
		value += x.Low * float64(s.Qty)
		j := c.setJSON(s.Num)
		j["price"] = x.Low
		groups[x.Kind] = append(groups[x.Kind], j)
	}
	a.prices.mu.Lock()
	defer a.prices.mu.Unlock()
	reply(w, obj{"value": value, "pending": pending, "us": len(groups[priceUS]), "world": groups[priceWorld],
		"incomplete": groups[priceIncomplete], "none": groups[""], "running": a.prices.running,
		"done": a.prices.done, "total": a.prices.total, "error": a.prices.err})
}

func (a *App) hSaveBrickOwl(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if !body(w, r, &in) {
		return
	}
	key := strings.TrimSpace(in.Key)
	if key != "" { // try both requests the app makes, with a set that is easy to find
		o := a.owl(key)
		tick := time.NewTicker(o.pace())
		defer tick.Stop()
		o.tick = tick.C
		item, err := o.find(r.Context(), []owlID{{"10497-1", "set_number", "Set"}})
		if err == nil && item == "" {
			err = errors.New("Brick Owl's answer was not in the expected form")
		}
		if err == nil {
			_, err = o.lots(r.Context(), item, true)
		}
		if err != nil {
			fail(w, http.StatusBadGateway, sentence(err.Error()))
			return
		}
	}
	if err := a.saveSettings(func(s *Settings) { s.BrickOwlKey = key }); err != nil {
		fail(w, 500, "Settings could not be saved: "+err.Error())
		return
	}
	a.prices.retry()
	reply(w, obj{"ok": true})
}

func sentence(s string) string { return strings.ToUpper(s[:1]) + s[1:] + "." }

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
