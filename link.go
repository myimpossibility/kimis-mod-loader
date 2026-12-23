package main

// One-click install. A button on a website opens an address like
//   kimismods://get/dash-jump-animations?color=Red
// and Windows hands it to this program. It names a mod in the catalogue and
// nothing else, so a page can never make the loader fetch a file of its own
// choosing, and the player is still asked before anything is added.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const scheme = "kimismods"

type Link struct {
	ID    string `json:"id"`
	Color string `json:"color"`
}

var linkForm = regexp.MustCompile(`(?i)^` + scheme + `:/{0,2}get/([a-z0-9][a-z0-9-]{0,59})/?(?:\?color=([a-z0-9 %+-]{1,60}))?$`)

func isLink(s string) bool { return strings.HasPrefix(strings.ToLower(s), scheme+":") }

func parseLink(s string) (*Link, error) {
	m := linkForm.FindStringSubmatch(s)
	if m == nil {
		return nil, errors.New("that link is not one the loader knows")
	}
	c, err := url.QueryUnescape(m[2])
	if err != nil {
		return nil, errors.New("that link is not one the loader knows")
	}
	return &Link{strings.ToLower(m[1]), clip(c, 40)}, nil
}

// The open loader leaves a note of where it is, so that opening it again, or
// following a link, reaches the window that is already there.
type whereabouts struct {
	Host string `json:"host"`
	Key  string `json:"key"`
}

func hereFile() string { return filepath.Join(dataDir(), "open.json") }

func leaveNote(host, key string) {
	b, _ := json.Marshal(whereabouts{host, key})
	writeFile(hereFile(), b)
}

// handOver gives the loader that is already open a link to follow.
func handOver(link string) error {
	b, err := os.ReadFile(hereFile())
	if err != nil {
		return err
	}
	var w whereabouts
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	if !strings.HasPrefix(w.Host, "127.0.0.1:") {
		return errors.New("no loader there")
	}
	j, _ := json.Marshal(map[string]string{"link": link})
	r, err := http.NewRequest("POST", "http://"+w.Host+"/api/link", bytes.NewReader(j))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: "kml", Value: w.Key})
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New("the open loader did not answer")
	}
	return nil
}
