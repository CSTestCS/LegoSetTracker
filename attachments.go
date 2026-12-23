package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Attachment is a PDF the user added to a set. The files are the user's own, so
// they live beside the collection and not in the cache.
type Attachment struct {
	ID    string `json:"id"`
	Set   string `json:"set"`
	Title string `json:"title"`
	Kind  string `json:"kind"` // main or alt, like Booklet.Kind
	Added string `json:"added"`
}

const maxPDF = 1 << 30

func (a *App) attachDir() string { return filepath.Join(a.dataDir, "attached-pdfs") }

func (a *App) attachments() ([]Attachment, error) {
	var l []Attachment
	err := readJSON(filepath.Join(a.attachDir(), "list.json"), &l)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return l, err
}

func (a *App) hAttached(w http.ResponseWriter, r *http.Request) {
	a.pdfMu.Lock()
	l, err := a.attachments()
	a.pdfMu.Unlock()
	if err != nil {
		fail(w, 500, "The list of attached PDFs could not be read: "+err.Error())
		return
	}
	num := r.URL.Query().Get("num")
	out := []Attachment{}
	for _, x := range l {
		if x.Set == num {
			out = append(out, x)
		}
	}
	reply(w, out)
}

// hAttach stores the request body as a PDF of a set.
func (a *App) hAttach(w http.ResponseWriter, r *http.Request, c *Catalog, o *Owned) {
	q := r.URL.Query()
	at := Attachment{Set: q.Get("num"), Kind: q.Get("kind"), Title: strings.TrimSpace(q.Get("title")), Added: time.Now().Format(time.RFC3339)}
	if c.Sets[at.Set] == nil || (at.Kind != "main" && at.Kind != "alt") {
		fail(w, 400, "Invalid request.")
		return
	}
	if at.Title == "" {
		at.Title = "Instructions"
	}
	br := bufio.NewReader(http.MaxBytesReader(w, r.Body, maxPDF))
	// The marker may follow a little leading junk, which PDF readers accept.
	if head, _ := br.Peek(1024); !bytes.Contains(head, []byte("%PDF-")) {
		fail(w, 400, "That file is not a PDF.")
		return
	}
	bad := func(err error) { fail(w, 500, "The PDF could not be saved: "+err.Error()) }
	if err := os.MkdirAll(a.attachDir(), 0o755); err != nil {
		bad(err)
		return
	}
	f, err := os.CreateTemp(a.attachDir(), "upload-*")
	if err != nil {
		bad(err)
		return
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, br)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		bad(err)
		return
	}
	var id [12]byte
	rand.Read(id[:])
	at.ID = hex.EncodeToString(id[:])

	a.pdfMu.Lock()
	defer a.pdfMu.Unlock()
	l, err := a.attachments()
	if err == nil {
		dst := filepath.Join(a.attachDir(), at.ID+".pdf")
		if err = os.Rename(f.Name(), dst); err == nil {
			if err = writeJSON(filepath.Join(a.attachDir(), "list.json"), append(l, at)); err != nil {
				os.Remove(dst)
			}
		}
	}
	if err != nil {
		bad(err)
		return
	}
	reply(w, at)
}

func (a *App) hDetach(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !body(w, r, &in) {
		return
	}
	a.pdfMu.Lock()
	defer a.pdfMu.Unlock()
	l, err := a.attachments()
	i := slices.IndexFunc(l, func(x Attachment) bool { return x.ID == in.ID })
	if err == nil && i < 0 {
		fail(w, 404, "That PDF is no longer attached.")
		return
	}
	if err == nil {
		err = writeJSON(filepath.Join(a.attachDir(), "list.json"), slices.Delete(l, i, i+1))
	}
	if err != nil {
		fail(w, 500, "The PDF could not be removed: "+err.Error())
		return
	}
	os.Remove(filepath.Join(a.attachDir(), in.ID+".pdf")) // the id is known to be ours
	reply(w, obj{"ok": true})
}
