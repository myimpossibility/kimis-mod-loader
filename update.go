package main

// Telling the player about a new version. loader.json sits beside the catalogue
// and says what the newest one is. The loader never downloads or replaces a
// program: it opens the page to get it from, and the player does the rest.

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

const downloadPage = "https://github.com/myimpossibility/kimis-mods#get-the-loader"

type Release struct {
	KML     string   `json:"kml"`
	Version string   `json:"version"`
	URL     string   `json:"url"`
	Sha256  string   `json:"sha256"`
	Size    int64    `json:"size"`
	Notes   []string `json:"notes"`
}

// newer says whether version a comes after version b.
func newer(a, b string) bool {
	n := func(s string) (o [3]int, ok bool) {
		p := strings.Split(s, ".")
		if len(p) > 3 {
			return o, false
		}
		for i, x := range p {
			v, err := strconv.Atoi(x)
			if err != nil || v < 0 {
				return o, false
			}
			o[i] = v
		}
		return o, true
	}
	x, ok1 := n(a)
	y, ok2 := n(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// checkUpdate gives the newest version, or nil when this is it.
func (e *Engine) checkUpdate() (*Release, error) {
	base, err := url.Parse(e.catalogueURL())
	if err != nil {
		return nil, err
	}
	at, _ := base.Parse("loader.json")
	b, err := fetch(at.String(), 1<<20)
	if err == errNotThere {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := &Release{}
	if json.Unmarshal(b, r) != nil || r.KML != "loader" {
		return nil, errors.New("the update notice is damaged")
	}
	if !newer(r.Version, version) {
		return nil, nil
	}
	return r, nil
}
