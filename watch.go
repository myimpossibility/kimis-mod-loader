package main

// Keeping mods in after Brawlhalla updates. While the loader is open its page
// is told as soon as Steam replaces something. If the player asks for it, a
// small copy also waits in the background and offers to put the mods back.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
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

// steamDone says whether Steam has nothing left to do. A game that is not
// Steam's is always done.
func steamDone(game string) bool {
	n, ok := steamFlags(game)
	return !ok || n == 4
}

// glance reads only what is needed to see whether the game has replaced mods.
func glance(data string) *Engine {
	e := &Engine{data: data}
	b, err := os.ReadFile(filepath.Join(data, "state.json"))
	if err != nil || json.Unmarshal(b, &e.st) != nil || !isGame(e.st.Game) || len(e.st.Installed) == 0 {
		return nil
	}
	return e
}

func stamp(p string) string {
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return fi.ModTime().String()
}

// watch is the background copy.
func watch() {
	const mine = "KimisModLoaderWatch"
	ok, _ := claim(mine)
	for i := 0; !ok && i < 5; i++ { // the one before may still be closing
		time.Sleep(time.Second)
		ok, _ = claim(mine)
	}
	if !ok {
		return
	}
	exe, _ := thisProgram()
	born, every := stamp(exe), time.Minute
	if s, err := strconv.Atoi(os.Getenv("KML_WATCH_EVERY")); err == nil && s > 0 {
		every = time.Duration(s) * time.Second
	}
	seen, asked := 0, false
	for {
		time.Sleep(every)
		if !watching() {
			return
		}
		if now := stamp(exe); now != "" && now != born { // the loader has updated itself
			exec.Command(exe, "--watch").Start()
			return
		}
		e := glance(dataDir())
		if e == nil || !e.updated() {
			seen, asked = 0, false
			continue
		}
		if !steamDone(e.st.Game) || gameRunning() {
			seen = 0
			continue
		}
		// two looks in a row, so that an update is never caught halfway
		if seen++; seen < 2 || asked {
			continue
		}
		free, release := claim(mainName)
		if !free {
			continue // the loader is open and says so itself
		}
		release()
		asked = true
		if !askUser("Brawlhalla has updated, and that took your mods out.\n\nPut them back now?") {
			continue
		}
		if free, release = claim(mainName); !free {
			continue
		}
		msg := putBack()
		release()
		tellUser(msg)
	}
}

// putBack applies exactly what was in the game before the update, leaving
// alone anything chosen since but not applied.
func putBack() string {
	e, err := openEngine(dataDir())
	if err != nil {
		return "Your mods could not be put back.\n\n" + err.Error()
	}
	r, err := e.Restore()
	if err != nil {
		return "Your mods could not be put back.\n\n" + sentence(err.Error()) + "."
	}
	if n := append(r.Failed, r.Notes...); len(n) > 0 {
		return "Your mods are back in the game.\n\n" + strings.Join(n, "\n\n")
	}
	return "Your mods are back in the game."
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
