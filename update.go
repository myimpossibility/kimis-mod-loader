package main

// The loader keeping itself up to date. loader.json sits beside the catalogue
// and says what the newest version is. A download is only put in place once it
// matches the fingerprint listed there and has shown that it runs here.

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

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
	if json.Unmarshal(b, r) != nil || r.KML != "loader" || len(r.Sha256) != 64 {
		return nil, errors.New("the update notice is damaged")
	}
	if !newer(r.Version, version) {
		return nil, nil
	}
	u, err := at.Parse(r.URL)
	if err != nil {
		return nil, errors.New("the update notice is damaged")
	}
	r.URL = u.String()
	return r, nil
}

func thisProgram() (string, error) {
	x, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(x)
}

// installUpdate puts the new version where this one is. Windows lets a running
// program be renamed but not replaced, so this one steps aside first.
func installUpdate(r *Release, exe string) error {
	b, err := fetch(r.URL, 100<<20)
	if err != nil {
		return err
	}
	if sum(b) != strings.ToLower(r.Sha256) {
		return errors.New("the download did not match what was published, so nothing was changed")
	}
	fresh, old := strings.TrimSuffix(exe, ".exe")+".new.exe", exe+".old"
	if err := os.WriteFile(fresh, b, 0o755); err != nil {
		return errors.New("the loader cannot write to the folder it is in. Move it somewhere like Documents and try again")
	}
	defer os.Remove(fresh)
	note := filepath.Join(dataDir(), "check.txt")
	os.Remove(note)
	defer os.Remove(note)
	c := exec.Command(fresh, "--check", note)
	if err := c.Start(); err != nil {
		return errors.New("Windows would not run the new version, so the old one was kept. An antivirus may be blocking it")
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		c.Process.Kill()
		<-done
	}
	if v, _ := os.ReadFile(note); string(v) != r.Version {
		return errors.New("the new version did not start properly, so the old one was kept")
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return errors.New("the loader could not step aside for the new version. Close any other copy of it and try again")
	}
	if err := os.Rename(fresh, exe); err != nil {
		os.Rename(old, exe)
		return errors.New("the new version could not be put in place, so the old one was kept")
	}
	return nil
}

// sweep clears away the version that was replaced, once it has closed.
func sweep(exe string) {
	for i := 0; i < 100; i++ {
		if err := os.Remove(exe + ".old"); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(time.Second)
	}
}
