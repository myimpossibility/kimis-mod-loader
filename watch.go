package main

// Keeping mods in after Brawlhalla updates. While the loader is open its page
// is told as soon as Steam replaces something, and Play looks again first.

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

const steamID = "291550"

var stateFlags = regexp.MustCompile(`"StateFlags"\s+"(\d+)"`)

// steamFlags reads what Steam says it is doing with the game. 4 means fully
// installed with nothing waiting.
func steamFlags(game string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(game)), "appmanifest_"+steamID+".acf"))
	if err != nil {
		return 0, false
	}
	m := stateFlags.FindSubmatch(b)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(string(m[1]))
	return n, err == nil
}

// steamBusy says whether Steam is writing to the game at this moment: update
// running, downloading, staging or committing.
func steamBusy(game string) bool {
	n, ok := steamFlags(game)
	return ok && n&(256|1048576|2097152|4194304) != 0
}

// Restore puts back what the last Apply put in, and leaves what is chosen now
// as it is.
func (e *Engine) Restore() (*Report, error) {
	e.mu.Lock()
	off, colors, order := e.st.Off, e.st.Colors, append([]string{}, e.st.Applied...)
	if len(order) == 0 {
		e.mu.Unlock()
		return nil, errors.New("there were no mods in the game")
	}
	was := map[string]string{}
	for k, v := range colors {
		was[k] = v
	}
	for k, v := range e.st.Wore {
		was[k] = v
	}
	e.st.Off, e.st.Colors = e.st.WoreOff, was
	err := e.loadMods()
	e.mu.Unlock()
	var r *Report
	if err == nil {
		r, err = e.Apply(order)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.st.Off, e.st.Colors = off, colors
	if err2 := e.loadMods(); err == nil {
		err = err2
	}
	if err2 := e.save(); err == nil {
		err = err2
	}
	return r, err
}
