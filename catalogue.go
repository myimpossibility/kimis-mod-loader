package main

// The catalogue is one JSON file and a folder of .kmod files on any web host.
// Every download is checked against the fingerprint the catalogue lists.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultCatalogue = "https://raw.githubusercontent.com/myimpossibility/kimis-mods/main/catalogue.json"

type Listing struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Author  string   `json:"author"`
	Version string   `json:"version"`
	Note    string   `json:"note"`
	Kind    string   `json:"kind"`
	Layout  bool     `json:"layout"`
	Files   int      `json:"files"`
	Size    int64    `json:"size"`
	Sha256  string   `json:"sha256"`
	URL     string   `json:"url"`
	Preview string   `json:"preview,omitempty"`
	Face    *Face    `json:"face,omitempty"`
	Parts   []string `json:"parts,omitempty"`
	Colors  []Swatch `json:"colors,omitempty"`
	Updated string   `json:"updated"`
}

// Swatch is one of a listed mod's colors, with its own picture.
type Swatch struct {
	Name string `json:"name"`
	Hex  string `json:"hex"`
	Face *Face  `json:"face,omitempty"`
}
type Catalogue struct {
	KML  string    `json:"kml"`
	Ver  int       `json:"version"`
	Mods []Listing `json:"mods"`
}

var web = &http.Client{Timeout: 3 * time.Minute}

func (e *Engine) catalogueURL() string {
	if e.st.Catalogue != "" {
		return e.st.Catalogue
	}
	return defaultCatalogue
}

func fetch(u string, max int64) ([]byte, error) {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && !(p.Scheme == "http" && p.Hostname() == "127.0.0.1")) {
		return nil, errors.New("not a secure address")
	}
	r, err := web.Get(u)
	if err != nil {
		return nil, errors.New("could not reach it. Check your connection and try again")
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return nil, errNotThere
	}
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("the server said %d", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, errors.New("the download was cut short")
	}
	if int64(len(b)) > max {
		return nil, errors.New("the download is too big")
	}
	return b, nil
}

var errNotThere = errors.New("nothing is published there yet")

func (e *Engine) fetchCatalogue() (*Catalogue, error) {
	b, err := fetch(e.catalogueURL(), 4<<20)
	if err != nil {
		return nil, err
	}
	c := &Catalogue{}
	if json.Unmarshal(b, c) != nil || c.KML != "catalogue" {
		return nil, errors.New("the catalogue is damaged")
	}
	base, _ := url.Parse(e.catalogueURL())
	ok := []Listing{}
	for _, l := range c.Mods {
		u, err := base.Parse(l.URL)
		if err != nil || l.ID != slug(l.ID) || len(l.Sha256) != 64 {
			continue
		}
		l.URL = u.String()
		if l.Preview != "" {
			if u, err := base.Parse(l.Preview); err == nil {
				l.Preview = u.String()
			}
		}
		full := func(f *Face) *Face {
			if f == nil || !f.ok() {
				return nil
			}
			u, err := base.Parse(f.File)
			if err != nil {
				return nil
			}
			f.File = u.String()
			return f
		}
		l.Face = full(l.Face)
		if len(l.Colors) > maxColors {
			l.Colors = nil
		}
		for i := range l.Colors {
			l.Colors[i].Hex, l.Colors[i].Face = cleanHex(l.Colors[i].Hex), full(l.Colors[i].Face)
		}
		ok = append(ok, l)
	}
	c.Mods = ok
	return c, nil
}

func (e *Engine) download(l Listing) (string, error) {
	b, err := fetch(l.URL, maxFile)
	if err != nil {
		return "", err
	}
	if sum(b) != strings.ToLower(l.Sha256) {
		return "", errors.New("the download does not match the catalogue, so it was not installed")
	}
	ids, _, err := e.Import([]dropped{{l.ID + ".kmod", b}})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func (m *Mod) kind() string {
	art := false
	for _, f := range m.Files {
		art = art || strings.HasPrefix(strings.ToLower(f), "mapart/")
	}
	switch stage := art || len(m.Stages) > 0; {
	case stage && len(m.Patches) > 0:
		return "Art and maps"
	case stage:
		return "Map"
	}
	return "Art"
}

func (m *Mod) layout() bool {
	for _, s := range m.Stages {
		if s.Layout {
			return true
		}
	}
	return false
}

type Details struct{ ID, Name, Author, Version, Note string }

// Share saves a mod's details, writes its .kmod, and lists it in a catalogue
// beside it. That folder is exactly what has to be put online.
func (e *Engine) Share(d Details) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[d.ID]
	if m == nil {
		return "", errors.New("that mod is not in your library")
	}
	if strings.TrimSpace(d.Name) == "" {
		return "", errors.New("give it a name")
	}
	m.Name, m.Author, m.ModVersion, m.Note = clip(d.Name, 48), clip(d.Author, 40), clip(d.Version, 16), clip(d.Note, 400)
	if err := m.saveMeta(); err != nil {
		return "", err
	}
	b, err := m.pack()
	if err != nil {
		return "", err
	}
	dir := shareDir()
	out := filepath.Join(dir, "mods", m.ID+".kmod")
	if err := writeFile(out, b); err != nil {
		return "", err
	}
	l := Listing{ID: m.ID, Name: m.Name, Author: m.Author, Version: m.ModVersion, Note: m.Note, Kind: m.kind(), Parts: m.parts(), Layout: m.layout(),
		Files: len(m.keys), Size: int64(len(b)), Sha256: sum(b), URL: "mods/" + m.ID + ".kmod", Updated: time.Now().UTC().Format("2006-01-02")}
	if m.Preview != "" {
		if p, err := os.ReadFile(filepath.Join(m.dir, m.Preview)); err == nil {
			l.Preview = "previews/" + m.ID + path.Ext(m.Preview)
			if err := writeFile(filepath.Join(dir, filepath.FromSlash(l.Preview)), p); err != nil {
				return "", err
			}
		}
	}
	face := func(m *Mod, name string) (*Face, error) {
		if len(m.Faces) == 0 {
			return nil, nil
		}
		f := m.Faces[0]
		p, err := os.ReadFile(m.at(f.File))
		if err != nil {
			return nil, nil
		}
		f.File = "previews/" + name + ".webp"
		return &f, writeFile(filepath.Join(dir, filepath.FromSlash(f.File)), p)
	}
	for _, c := range m.Colors {
		f, err := face(m.in(c.Name), m.ID+"-"+c.slug())
		if err != nil {
			return "", err
		}
		l.Colors = append(l.Colors, Swatch{c.Name, c.Hex, f})
	}
	if len(l.Colors) > 0 {
		l.Face = l.Colors[0].Face
	} else if l.Preview == "" {
		if l.Face, err = face(m, m.ID); err != nil {
			return "", err
		}
	}
	cf := filepath.Join(dir, "catalogue.json")
	c := Catalogue{KML: "catalogue", Ver: 1}
	if old, err := os.ReadFile(cf); err == nil {
		if json.Unmarshal(old, &c) != nil {
			return "", fmt.Errorf("%s is damaged, so the mod was packed but not listed", cf)
		}
	}
	list := []Listing{l}
	for _, x := range c.Mods {
		if x.ID != l.ID {
			list = append(list, x)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated > list[j].Updated })
	c.Mods = list
	j, _ := json.MarshalIndent(c, "", " ")
	return out, writeFile(cf, j)
}

func (e *Engine) SetPreview(id, name string, b []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil || !isPicture(name, b) || len(b) > 12<<20 {
		return errors.New("use a PNG, JPG or GIF under 12 MB")
	}
	old := m.Preview
	m.Preview = "preview" + strings.ToLower(path.Ext(name))
	if err := writeFile(filepath.Join(m.dir, m.Preview), b); err != nil {
		return err
	}
	if old != "" && old != m.Preview {
		os.Remove(filepath.Join(m.dir, old))
	}
	return m.saveMeta()
}

var errTooBig = errors.New("too big to be a Brawlhalla mod")
var errNothing = errors.New("nothing was dropped")

var cached struct {
	c  *Catalogue
	at time.Time
	mu sync.Mutex
}

func (e *Engine) fetchCatalogueCached() (*Catalogue, error) {
	cached.mu.Lock()
	defer cached.mu.Unlock()
	if cached.c != nil && time.Since(cached.at) < 5*time.Minute {
		return cached.c, nil
	}
	c, err := e.fetchCatalogue()
	if err == nil {
		cached.c, cached.at = c, time.Now()
	}
	return c, err
}
