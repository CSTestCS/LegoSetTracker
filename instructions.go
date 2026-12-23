package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) LegoSetTracker/1.0"

type Booklet struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Img   string `json:"img"`
	Kind  string `json:"kind"` // main, alt or info
	Saved bool   `json:"saved"`
}

type Instructions struct {
	Booklets []Booklet `json:"booklets"`
	Fetched  time.Time `json:"fetched"`
}

var (
	reNextData = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__"[^>]*>(.*?)</script>`)
	reAltIndex = regexp.MustCompile(`_(\d+)_BI_Build_Alt$`)
)

func legoNumber(setNum string) string {
	if i := strings.LastIndexByte(setNum, '-'); i > 0 {
		return setNum[:i]
	}
	return setNum
}

func httpGet(ctx context.Context, u string, hdr map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return http.DefaultClient.Do(req)
}

// fetchInstructions reads the booklet list embedded in LEGO's own building
// instructions page. An empty list means LEGO has none for this set.
func fetchInstructions(ctx context.Context, base, setNum string) (*Instructions, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := httpGet(ctx, base+url.PathEscape(legoNumber(setNum)), nil)
	if err != nil {
		return nil, errors.New("could not reach LEGO.com")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return &Instructions{Fetched: time.Now()}, nil
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("LEGO.com answered with status %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, errors.New("the connection to LEGO.com was interrupted")
	}
	return parseInstructions(b)
}

func parseInstructions(page []byte) (*Instructions, error) {
	errFormat := errors.New("LEGO.com has changed its page format, so the booklets could not be listed")
	m := reNextData.FindSubmatch(page)
	if m == nil {
		return nil, errFormat
	}
	var root any
	if json.Unmarshal(m[1], &root) != nil {
		return nil, errFormat
	}
	raw, ok := findKey(root, "buildingInstructions")
	if !ok {
		return nil, errFormat
	}
	var items []struct {
		Extra bool `json:"isAdditionalInfoBooklet"`
		PDF   struct {
			URL   string `json:"pdfUrl"`
			Cover struct {
				Src string `json:"src"`
			} `json:"coverImage"`
		} `json:"pdf"`
	}
	b, _ := json.Marshal(raw)
	if json.Unmarshal(b, &items) != nil {
		return nil, errFormat
	}
	out := &Instructions{Booklets: []Booklet{}, Fetched: time.Now()}
	mains := 0
	for _, it := range items {
		if !legoHost(it.PDF.URL) {
			continue
		}
		bk := Booklet{URL: it.PDF.URL, Kind: "main"}
		if legoHost(it.PDF.Cover.Src) {
			bk.Img = it.PDF.Cover.Src
		}
		if it.Extra {
			bk.Kind, bk.Title = classifyExtra(it.PDF.URL)
		} else {
			mains++
			bk.Title = fmt.Sprintf("Booklet %d", mains)
		}
		out.Booklets = append(out.Booklets, bk)
	}
	return out, nil
}

// classifyExtra names an extra booklet from its file name, e.g.
// "31088_X_Whale.pdf", "10497_01_BI_Build_Alt.pdf" or "10281_EN_Info_Booklet.pdf".
func classifyExtra(u string) (kind, title string) {
	pu, err := url.Parse(u)
	if err != nil {
		return "alt", "Alternate build"
	}
	name := strings.TrimSuffix(path.Base(pu.Path), ".pdf")
	if strings.Contains(strings.ToLower(name), "info") {
		return "info", "Information booklet"
	}
	if m := reAltIndex.FindStringSubmatch(name); m != nil {
		return "alt", "Alternate build " + strings.TrimLeft(m[1], "0")
	}
	if num, t, ok := strings.Cut(name, "_X_"); ok {
		t = strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(t, num), "_", " "))
		if t != "" {
			return "alt", t
		}
	}
	return "alt", "Alternate build"
}

func findKey(v any, key string) (any, bool) {
	switch t := v.(type) {
	case map[string]any:
		if x, ok := t[key]; ok {
			return x, true
		}
		for _, x := range t {
			if r, ok := findKey(x, key); ok {
				return r, true
			}
		}
	case []any:
		for _, x := range t {
			if r, ok := findKey(x, key); ok {
				return r, true
			}
		}
	}
	return nil, false
}

func legoHost(u string) bool {
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "https" && (p.Hostname() == "lego.com" || strings.HasSuffix(p.Hostname(), ".lego.com"))
}

func pdfID(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:12])
}

// savePDF downloads a booklet once; afterwards it opens offline.
func savePDF(ctx context.Context, dir, u string) (string, error) {
	id := pdfID(u)
	dst := filepath.Join(dir, id+".pdf")
	if _, err := os.Stat(dst); err == nil {
		return id, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	res, err := httpGet(ctx, u, nil)
	if err != nil {
		return "", errors.New("could not reach LEGO.com")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("LEGO.com answered with status %d", res.StatusCode)
	}
	f, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || (res.ContentLength > 0 && n != res.ContentLength) {
		return "", errors.New("the download was interrupted")
	}
	return id, os.Rename(f.Name(), dst)
}

type AltBuild struct {
	Num      string `json:"set_num"`
	Name     string `json:"name"`
	Year     int    `json:"year"`
	Parts    int    `json:"num_parts"`
	Img      string `json:"moc_img_url"`
	URL      string `json:"moc_url"`
	Designer string `json:"designer_name"`
}

// fetchAltBuilds lists fan-designed builds that use only this set's parts.
func fetchAltBuilds(ctx context.Context, base, key, setNum string) ([]AltBuild, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := []AltBuild{}
	for page := 1; page <= 10; page++ {
		u := fmt.Sprintf("%s/lego/sets/%s/alternates/?page_size=100&page=%d", base, url.PathEscape(setNum), page)
		res, err := httpGet(ctx, u, map[string]string{"Authorization": "key " + key})
		if err != nil {
			return nil, errors.New("could not reach Rebrickable")
		}
		var body struct {
			Next    *string    `json:"next"`
			Results []AltBuild `json:"results"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body)
		res.Body.Close()
		switch {
		case res.StatusCode == 401 || res.StatusCode == 403:
			return nil, errors.New("Rebrickable did not accept your API key")
		case res.StatusCode == 404:
			return out, nil
		case res.StatusCode != 200:
			return nil, fmt.Errorf("Rebrickable answered with status %d", res.StatusCode)
		case err != nil:
			return nil, errors.New("Rebrickable sent an unexpected answer")
		}
		out = append(out, body.Results...)
		if body.Next == nil {
			break
		}
	}
	return out, nil
}
