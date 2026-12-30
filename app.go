package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultCatalogURL = "https://cdn.rebrickable.com/media/downloads/"
	defaultLegoURL    = "https://www.lego.com/en-us/service/building-instructions/"
	defaultRebrickURL = "https://rebrickable.com/api/v3"
)

type Settings struct {
	RebrickableKey string `json:"rebrickableKey"`
	BrickOwlKey    string `json:"brickOwlKey"`
}

type App struct {
	dataDir, cacheDir               string // user data; re-downloadable files
	catalogURL, legoURL, rebrickURL string
	brickOwlURL, ratesURL           string
	prices                          *Prices
	fetchPic                        func(context.Context, string) ([]byte, error)

	// The phone version never uses the network and brings its files along.
	offline bool
	bundled fs.FS
	openURL func(string) error

	mu       sync.RWMutex // guards the fields below
	cat      *Catalog
	owned    *Owned
	coll     *Collection
	lib      *Library
	settings Settings
	loading  bool
	lastErr  string

	busy            atomic.Bool // a catalogue load or download is running
	dlDone, dlTotal atomic.Int64
	downloading     atomic.Bool
	pdfMu           sync.Mutex
}

func newApp(dataDir, cacheDir string) (*App, error) {
	for _, d := range []string{dataDir, cacheDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	coll, err := openCollection(dataDir)
	if err != nil {
		return nil, err
	}
	lib, err := openLibrary(dataDir)
	if err != nil {
		return nil, err
	}
	a := &App{dataDir: dataDir, cacheDir: cacheDir, coll: coll, lib: lib,
		catalogURL: defaultCatalogURL, legoURL: defaultLegoURL, rebrickURL: defaultRebrickURL,
		brickOwlURL: defaultBrickOwlURL, ratesURL: defaultRatesURL, prices: openPrices(cacheDir), fetchPic: fetchPicture,
		openURL: openExternal}
	if err := readJSON(a.settingsPath(), &a.settings); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.settings = Settings{}
	}
	return a, nil
}

func (a *App) settingsPath() string { return filepath.Join(a.dataDir, "settings.json") }
func (a *App) catalogDir() string   { return filepath.Join(a.cacheDir, "catalog") }
func (a *App) pdfDir() string       { return filepath.Join(a.cacheDir, "instructions") }

func (a *App) catalogFS() fs.FS {
	if a.bundled != nil {
		return a.bundled
	}
	return os.DirFS(a.catalogDir())
}

// start loads the saved catalogue, downloading it on the very first run.
func (a *App) start() {
	if !a.busy.CompareAndSwap(false, true) {
		return
	}
	a.setState(true, "")
	go func() {
		defer a.busy.Store(false)
		c, err := loadCatalog(a.catalogFS())
		if err != nil && !a.offline {
			err = a.downloadCatalog()
		} else if err == nil {
			a.install(c)
		}
		a.finish(err)
	}()
}

func (a *App) update() bool {
	if a.offline {
		a.start()
		return true
	}
	if !a.busy.CompareAndSwap(false, true) {
		return false
	}
	a.setState(true, "")
	go func() {
		defer a.busy.Store(false)
		a.finish(a.downloadCatalog())
	}()
	return true
}

func (a *App) setState(loading bool, msg string) {
	a.mu.Lock()
	a.loading, a.lastErr = loading, msg
	a.mu.Unlock()
}

func (a *App) finish(err error) {
	if err != nil {
		a.setState(false, err.Error())
	} else {
		a.setState(false, "")
	}
}

func (a *App) install(c *Catalog) {
	a.mu.Lock()
	a.cat = c
	a.owned = buildOwned(c, a.coll.Sets)
	a.mu.Unlock()
}

// downloadCatalog fetches into a staging folder and only replaces the current
// catalogue once the new one has loaded successfully.
func (a *App) downloadCatalog() error {
	stage := a.catalogDir() + ".new"
	os.RemoveAll(stage)
	defer os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	a.dlDone.Store(0)
	a.dlTotal.Store(0)
	a.downloading.Store(true)
	defer a.downloading.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	errs := make(chan error, len(catalogFiles))
	for _, f := range catalogFiles {
		go func() { errs <- a.downloadFile(ctx, stage, f+".csv.gz") }()
	}
	var first error
	for range catalogFiles {
		if err := <-errs; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	if first != nil {
		return first
	}
	a.downloading.Store(false)
	c, err := loadCatalog(os.DirFS(stage))
	if err != nil {
		return fmt.Errorf("the downloaded catalogue could not be read: %w", err)
	}
	if err := swapDir(stage, a.catalogDir()); err != nil {
		return fmt.Errorf("the new catalogue could not be saved: %w", err)
	}
	a.install(c)
	return nil
}

// swapDir puts src in place of dst, restoring dst if that fails.
func swapDir(src, dst string) error {
	old := dst + ".old"
	os.RemoveAll(old)
	if err := os.Rename(dst, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		os.Rename(old, dst)
		return err
	}
	os.RemoveAll(old)
	return nil
}

type countWriter struct{ n *atomic.Int64 }

func (w countWriter) Write(p []byte) (int, error) { w.n.Add(int64(len(p))); return len(p), nil }

func (a *App) downloadFile(ctx context.Context, dir, name string) error {
	res, err := httpGet(ctx, a.catalogURL+name, map[string]string{"Accept-Encoding": "identity"})
	if err != nil {
		return errors.New("could not download the parts catalogue. Check your internet connection and try again")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the catalogue server answered with status %d for %s", res.StatusCode, name)
	}
	if res.ContentLength > 0 {
		a.dlTotal.Add(res.ContentLength)
	}
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	n, err := io.Copy(io.MultiWriter(f, countWriter{&a.dlDone}), res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || (res.ContentLength > 0 && n != res.ContentLength) {
		return errors.New("the catalogue download was interrupted. Please try again")
	}
	if t, err := http.ParseTime(res.Header.Get("Last-Modified")); err == nil {
		os.Chtimes(p, t, t) // the file date doubles as the catalogue date
	}
	return nil
}
