package main

// Installing. The rules that keep a player's game safe:
//
//   - Whatever a file was before the loader touched it is kept, and every
//     install is built from that copy, never from the loader's own last one.
//     If the player already had a mod in there, that is what is kept: new mods
//     go over it, and taking them out brings it back.
//   - Each file put into the game is remembered by its contents. If the game's
//     copy is no longer one of ours, Steam has replaced it, so the new one is
//     the original and the old kept copy is thrown away. That is what makes a
//     game update safe.
//   - Nothing is written until everything has been built.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type Installed struct {
	Van  string   `json:"van"` // the original's hash; empty when the game had no such file
	Outs []string `json:"outs"`
	Size int64    `json:"size"`
	Time int64    `json:"time"`
}
type State struct {
	Game      string                `json:"game"`
	Order     []string              `json:"order"` // switched on, last one wins
	Applied   []string              `json:"applied"`
	Partial   bool                  `json:"partial"`          // the last install left something out
	Colors    map[string]string     `json:"colors,omitempty"` // which color of a mod is chosen
	Wore      map[string]string     `json:"wore,omitempty"`   // and which one is in the game
	Installed map[string]*Installed `json:"installed"`
	Catalogue string                `json:"catalogue,omitempty"`
	Quiet     bool                  `json:"quiet,omitempty"`   // no sound on Apply
	Off       map[string][]string   `json:"off,omitempty"`     // parts of a mod that are left out
	WoreOff   map[string][]string   `json:"woreOff,omitempty"` // and which were, at the last Apply
	Loadouts  []Loadout             `json:"loadouts,omitempty"`
	MapPacks  []MapPack             `json:"mapPacks,omitempty"`
	Stages2   map[string]string     `json:"stages2,omitempty"` // which pack art is in each stage now
}
type Engine struct {
	mu   sync.Mutex
	data string
	st   State
	mods map[string]*Mod

	stageHash string
	stages    [][]byte
	stageKey  uint32
}

func openEngine(data string) (*Engine, error) {
	e := &Engine{data: data}
	if err := os.MkdirAll(filepath.Join(data, "mods"), 0o755); err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(filepath.Join(data, "state.json")); err == nil {
		if err := json.Unmarshal(b, &e.st); err != nil {
			return nil, fmt.Errorf("the loader's record of what it installed is damaged (%s)", filepath.Join(data, "state.json"))
		}
	}
	if e.st.Installed == nil {
		e.st.Installed = map[string]*Installed{}
	}
	if e.st.Game == "" || !isGame(e.st.Game) {
		e.st.Game = findGame()
	}
	return e, e.loadMods()
}

func (e *Engine) save() error {
	b, _ := json.MarshalIndent(e.st, "", " ")
	return writeFile(filepath.Join(e.data, "state.json"), b)
}

func isGame(d string) bool {
	if d == "" {
		return false
	}
	_, a := os.Stat(filepath.Join(d, "Brawlhalla.exe"))
	_, b := os.Stat(filepath.Join(d, "BrawlhallaAir.swf"))
	return a == nil && b == nil
}

func (e *Engine) SetGame(d string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	d = strings.Trim(strings.TrimSpace(d), `"`)
	if strings.EqualFold(filepath.Base(d), "Brawlhalla.exe") {
		d = filepath.Dir(d)
	}
	if !filepath.IsAbs(d) || !isGame(d) {
		return errors.New("Brawlhalla.exe is not in that folder")
	}
	if len(e.st.Installed) > 0 && !strings.EqualFold(d, e.st.Game) {
		return errors.New("take your mods out of the current game folder before changing it")
	}
	e.st.Game = d
	return e.save()
}

// locate gives a path the spelling the game's own folder uses.
func (e *Engine) locate(rel string) string {
	dir, out := e.st.Game, []string{}
	for _, s := range strings.Split(rel, "/") {
		if ds, err := os.ReadDir(dir); err == nil {
			for _, d := range ds {
				if strings.EqualFold(d.Name(), s) {
					s = d.Name()
					break
				}
			}
		}
		out = append(out, s)
		dir = filepath.Join(dir, s)
	}
	return strings.Join(out, "/")
}

func (e *Engine) gameFile(rel string) string {
	return filepath.Join(e.st.Game, filepath.FromSlash(rel))
}
func (e *Engine) keptFile(rel string) string {
	return filepath.Join(e.data, "originals", filepath.FromSlash(rel))
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// vanilla gives the game's own version of a file, even while a mod sits on it.
func (e *Engine) vanilla(rel string) ([]byte, bool, error) {
	cur, err := os.ReadFile(e.gameFile(rel))
	gone := os.IsNotExist(err)
	if err != nil && !gone {
		return nil, false, err
	}
	in := e.st.Installed[rel]
	if in == nil || (!gone && !has(in.Outs, sum(cur))) || (gone && in.Van != "") {
		return cur, !gone, nil
	}
	if in.Van == "" {
		return nil, false, nil
	}
	b, err := os.ReadFile(e.keptFile(rel))
	if err != nil || sum(b) != in.Van {
		return nil, false, fmt.Errorf("the kept copy of %s is missing. In Steam, right-click Brawlhalla > Properties > Installed Files > Verify integrity, then try again", path.Base(rel))
	}
	return b, true, nil
}

func (e *Engine) vanillaStages() ([][]byte, uint32, error) {
	if e.st.Game == "" {
		return nil, 0, errors.New("no game folder")
	}
	b, ok, err := e.vanilla(dynamic)
	if err != nil || !ok {
		return nil, 0, errors.New("Dynamic.swz is missing from the game")
	}
	h := sum(b)
	if h == e.stageHash {
		return e.stages, e.stageKey, nil
	}
	air, err := os.ReadFile(e.gameFile("BrawlhallaAir.swf"))
	if err != nil {
		return nil, 0, err
	}
	k, err := findSwzKey(air, b)
	if err != nil {
		return nil, 0, err
	}
	s, err := readSwz(b, k)
	if err != nil {
		return nil, 0, err
	}
	e.stageHash, e.stages, e.stageKey = h, s, k
	return s, k, nil
}

// ---- switching ----

func (e *Engine) without(id string) []string {
	o := []string{}
	for _, x := range e.st.Order {
		if x != id {
			o = append(o, x)
		}
	}
	return o
}

func (e *Engine) Toggle(id string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.mods[id] == nil {
		return errors.New("that mod is not in your library")
	}
	if !on || !has(e.st.Order, id) { // switching a mod on brings all of it
		e.setOff(id, nil)
	}
	e.st.Order = e.without(id)
	if on {
		e.st.Order = append(e.st.Order, id)
	}
	return e.save()
}

func (e *Engine) Remove(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.mods[id] == nil {
		return errors.New("that mod is not in your library")
	}
	if has(e.st.Applied, id) {
		return errors.New("it is still in the game. Switch it off and apply first")
	}
	e.st.Order = e.without(id)
	e.setOff(id, nil)
	if err := os.RemoveAll(e.modDir(id)); err != nil {
		return err
	}
	e.loadMods()
	return e.save()
}

// ---- what meets what ----

type Meet struct {
	A     string `json:"a"`
	B     string `json:"b"` // the one that wins where they overlap
	Path  string `json:"path"`
	Count int    `json:"count"` // how many things both change; 0 means both fit
}

func (e *Engine) meets(order []string, off map[string][]string) []Meet {
	out := []Meet{}
	for i, a := range order {
		for _, b := range order[i+1:] {
			x, y := e.mods[a], e.mods[b]
			if x == nil || y == nil {
				continue
			}
			for p, ks := range x.keys {
				o, ok := y.keys[p]
				if !ok || !uses(off, a, p) || !uses(off, b, p) {
					continue
				}
				n := 0
				for k := range ks {
					if o[k] {
						n++
					}
				}
				out = append(out, Meet{a, b, p, n})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].A+out[i].B+out[i].Path < out[j].A+out[j].B+out[j].Path })
	return out
}

// ---- applying ----

// oldMod marks a note that a file already had a mod in it.
const oldMod = "old:"

type op struct {
	Rel    string `json:"rel"`
	Src    string `json:"src"` // empty means take the file away
	Hash   string `json:"hash"`
	newVan string
}
type plan struct {
	Game string `json:"game"`
	Ops  []op   `json:"ops"`
}
type outcome struct {
	Done   []string          `json:"done"`
	Failed map[string]string `json:"failed"`
}
type Report struct {
	Files  int      `json:"files"`
	Mods   int      `json:"mods"`
	Notes  []string `json:"notes"`
	Failed []string `json:"failed"`
}

// Apply makes the game match the given mods, in order. An empty list puts
// every file back to the game's own.
func (e *Engine) Apply(order []string) (*Report, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !isGame(e.st.Game) {
		return nil, errors.New("find your Brawlhalla folder first")
	}
	if gameRunning() {
		return nil, errors.New("close Brawlhalla first, then apply again")
	}
	if steamBusy(e.st.Game) {
		return nil, errors.New("Steam is updating Brawlhalla right now. Wait for it to finish, then apply")
	}
	rep := &Report{Notes: []string{}, Failed: []string{}}
	type want struct {
		rel  string
		mods []*Mod
	}
	wants := map[string]*want{}
	var ids []string
	for _, id := range order {
		m := e.mods[id]
		if m == nil {
			continue
		}
		ids = append(ids, id)
		add := func(p string) {
			if !uses(e.st.Off, id, p) {
				return
			}
			rel := e.locate(p)
			k := strings.ToLower(rel)
			if wants[k] == nil {
				wants[k] = &want{rel: rel}
			}
			if l := wants[k].mods; len(l) == 0 || l[len(l)-1] != m {
				wants[k].mods = append(l, m)
			}
		}
		for _, p := range m.Patches {
			add(p.Path)
		}
		for _, p := range m.Files {
			add(p)
		}
		if len(m.Stages) > 0 {
			add(dynamic)
		}
	}

	stage := filepath.Join(e.data, "staging")
	os.RemoveAll(stage)
	defer os.RemoveAll(stage)
	pl := plan{Game: e.st.Game}
	keep := map[string]bool{}
	var over []string // files that had someone else's mod in them
	keys := make([]string, 0, len(wants))
	for k := range wants {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w := wants[k]
		van, exists, err := e.vanilla(w.rel)
		if err != nil {
			return nil, err
		}
		out, notes, err := e.build(w.rel, van, exists, w.mods)
		for _, n := range notes {
			if f, ok := strings.CutPrefix(n, oldMod); ok {
				over = append(over, f)
			} else {
				rep.Notes = append(rep.Notes, n)
			}
		}
		if err != nil {
			rep.Failed = append(rep.Failed, err.Error())
			continue
		}
		if out == nil {
			continue
		}
		keep[w.rel] = true
		h := sum(out)
		o := op{Rel: w.rel, Hash: h}
		if exists {
			o.newVan = sum(van)
			if b, err := os.ReadFile(e.keptFile(w.rel)); err != nil || sum(b) != o.newVan {
				if err := writeFile(e.keptFile(w.rel), van); err != nil {
					return nil, fmt.Errorf("could not keep a copy of %s, so nothing was changed: %w", w.rel, err)
				}
			}
		}
		if cur, err := os.ReadFile(e.gameFile(w.rel)); err == nil && sum(cur) == h {
			if e.st.Installed[w.rel] == nil {
				if o.newVan == h {
					rep.Notes = append(rep.Notes, fmt.Sprintf("%s was already in the game, so switching it off will not bring back the original. Verify integrity in Steam does.", path.Base(w.rel)))
				}
				fi, _ := os.Stat(e.gameFile(w.rel))
				e.st.Installed[w.rel] = &Installed{o.newVan, []string{h}, fi.Size(), fi.ModTime().UnixNano()}
			}
			rep.Files++
			continue
		}
		o.Src = filepath.Join(stage, fmt.Sprint(len(pl.Ops)))
		if err := writeFile(o.Src, out); err != nil {
			return nil, err
		}
		pl.Ops = append(pl.Ops, o)
	}
	if len(over) > 0 {
		rep.Notes = append(rep.Notes, "Your game already had older mods in "+strings.Join(over, ", ")+". These went in over them. Taking your mods out brings the older ones back. To clear those too, verify integrity in Steam.")
	}
	// anything installed before that is no longer wanted goes back
	for rel, in := range e.st.Installed {
		if keep[rel] {
			continue
		}
		cur, err := os.ReadFile(e.gameFile(rel))
		if err != nil || !has(in.Outs, sum(cur)) || sum(cur) == in.Van {
			delete(e.st.Installed, rel) // the game has already moved on from ours
			os.Remove(e.keptFile(rel))
			continue
		}
		if in.Van == "" {
			pl.Ops = append(pl.Ops, op{Rel: rel})
			continue
		}
		b, _, err := e.vanilla(rel)
		if err != nil {
			return nil, err
		}
		src := filepath.Join(stage, fmt.Sprint(len(pl.Ops)))
		if err := writeFile(src, b); err != nil {
			return nil, err
		}
		pl.Ops = append(pl.Ops, op{Rel: rel, Src: src, Hash: in.Van, newVan: in.Van})
	}

	// Note what is about to be written first. If the power goes halfway, the
	// next run still knows these files are ours and not the game's.
	for _, o := range pl.Ops {
		if !keep[o.Rel] {
			continue
		}
		in := e.st.Installed[o.Rel]
		if in == nil {
			in = &Installed{}
			e.st.Installed[o.Rel] = in
		}
		in.Van = o.newVan
		in.Outs = append(in.Outs, o.Hash)
	}
	if err := e.save(); err != nil {
		return nil, err
	}
	res := outcome{Failed: map[string]string{}}
	if len(pl.Ops) > 0 {
		var err error
		if res, err = commit(e.data, pl); err != nil {
			return nil, err
		}
	}
	for _, o := range pl.Ops {
		if msg, bad := res.Failed[o.Rel]; bad || !has(res.Done, o.Rel) {
			if msg == "" {
				msg = "was not written"
			}
			rep.Failed = append(rep.Failed, path.Base(o.Rel)+": "+msg)
			continue
		}
		if !keep[o.Rel] {
			delete(e.st.Installed, o.Rel)
			os.Remove(e.keptFile(o.Rel))
			rep.Files++
			continue
		}
		in := e.st.Installed[o.Rel]
		in.Outs = []string{o.Hash}
		if fi, err := os.Stat(e.gameFile(o.Rel)); err == nil {
			in.Size, in.Time = fi.Size(), fi.ModTime().UnixNano()
		}
		rep.Files++
	}
	rep.Mods = len(ids)
	e.st.Applied = append([]string{}, ids...)
	e.st.Wore = map[string]string{}
	for _, id := range ids {
		if c := e.mods[id].Color; c != "" {
			e.st.Wore[id] = c
		}
	}
	e.st.WoreOff = map[string][]string{}
	for _, id := range ids {
		if o := e.st.Off[id]; len(o) > 0 {
			e.st.WoreOff[id] = append([]string{}, o...)
		}
	}
	e.st.Partial = len(rep.Failed) > 0
	return rep, e.save()
}

// build makes one game file out of the original and every mod that wants it.
func (e *Engine) build(rel string, van []byte, exists bool, mods []*Mod) ([]byte, []string, error) {
	var notes []string
	file := path.Base(rel)
	low := strings.ToLower(rel)
	switch {
	case low == strings.ToLower(dynamic):
		base, key, err := e.vanillaStages()
		if err != nil {
			return nil, nil, err
		}
		out := append([][]byte{}, base...)
		for _, m := range mods {
			for _, s := range m.Stages {
				x, err := os.ReadFile(filepath.Join(m.dir, filepath.FromSlash(s.File)))
				if err != nil {
					return nil, nil, err
				}
				hit := false
				for i, b := range base {
					if levelName(b) == s.Name {
						out[i], hit = x, true
						if s.Base != "" && s.Base != sum(b) {
							notes = append(notes, fmt.Sprintf("Brawlhalla has changed the stage %s since %s was made. If it plays oddly, switch that mod off.", s.Name, m.Name))
						}
					}
				}
				if !hit {
					notes = append(notes, fmt.Sprintf("Brawlhalla no longer has the stage %s from %s.", s.Name, m.Name))
				}
			}
		}
		b := writeSwz(out, key)
		// the game would only fail to start, so read it back before it goes in
		if chk, err := readSwz(b, key); err != nil || len(chk) != len(out) {
			return nil, nil, errors.New("the stage archive did not come out right, so it was left alone")
		}
		return b, notes, nil

	case strings.HasSuffix(low, ".swf"):
		if !exists {
			return nil, []string{fmt.Sprintf("Brawlhalla no longer has %s, so that part was left out.", file)}, nil
		}
		s, err := parseSwf(van)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		if in := e.st.Installed[rel]; in == nil || in.Van != sum(van) {
			if looksModded(s) {
				notes = append(notes, oldMod+file)
			}
		}
		all := map[int]change{}
		for _, m := range mods {
			for _, pp := range m.Patches {
				if !strings.EqualFold(pp.Path, rel) {
					continue
				}
				p, err := m.patch(pp.Path)
				if err != nil {
					return nil, nil, fmt.Errorf("%s: %w", m.Name, err)
				}
				ch, lost := p.retarget(s)
				if lost > 0 {
					notes = append(notes, fmt.Sprintf("%s: %d of the %d shapes it changes in %s are different in this version of the game, so those were left alone.", m.Name, lost, len(p.changes), file))
				}
				for id, c := range ch {
					all[id] = c
				}
			}
		}
		if len(all) == 0 {
			return nil, notes, nil
		}
		b, err := buildSwf(s, all)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		if _, err := parseSwf(b); err != nil {
			return nil, nil, fmt.Errorf("%s did not come out right, so it was left alone", file)
		}
		return b, notes, nil
	}
	m := mods[len(mods)-1]
	for _, p := range m.Files {
		if strings.EqualFold(p, rel) {
			b, err := os.ReadFile(m.at("files/" + p))
			return b, nil, err
		}
	}
	return nil, nil, nil
}

// updated says whether Steam has replaced files this loader installed.
func (e *Engine) updated() bool {
	for rel, in := range e.st.Installed {
		fi, err := os.Stat(e.gameFile(rel))
		if err == nil && fi.Size() == in.Size && fi.ModTime().UnixNano() == in.Time {
			continue
		}
		b, err := os.ReadFile(e.gameFile(rel))
		if err != nil || !has(in.Outs, sum(b)) {
			return true
		}
	}
	return false
}

// ---- the only code that writes to the game ----

func runPlan(p plan) outcome {
	r := outcome{Done: []string{}, Failed: map[string]string{}}
	for _, o := range p.Ops {
		err := func() error {
			if err := safeRel(o.Rel); err != nil {
				return err
			}
			if !isGame(p.Game) {
				return errors.New("not a Brawlhalla folder")
			}
			dst := filepath.Join(p.Game, filepath.FromSlash(o.Rel))
			if o.Src == "" {
				os.Chmod(dst, 0o644)
				if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
					return err
				}
				return nil
			}
			b, err := os.ReadFile(o.Src)
			if err != nil {
				return err
			}
			if sum(b) != o.Hash {
				return errors.New("changed while it was being installed")
			}
			return writeFile(dst, b)
		}()
		if err != nil {
			var le *os.LinkError
			var pe *os.PathError
			if errors.As(err, &le) {
				err = le.Err
			} else if errors.As(err, &pe) {
				err = pe.Err
			}
			r.Failed[o.Rel] = "could not be changed (" + strings.ToLower(strings.TrimRight(err.Error(), ".")) + ")"
		} else {
			r.Done = append(r.Done, o.Rel)
		}
	}
	return r
}

func canWrite(dir string) bool {
	f, err := os.CreateTemp(dir, ".kml-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

// commit writes the files, asking Windows for permission only if it must.
func commit(data string, p plan) (outcome, error) {
	if canWrite(p.Game) && alwaysElevate == "" {
		r := runPlan(p)
		// a folder can be writable while a file in it is not
		if len(r.Failed) == 0 || !canElevate {
			return r, nil
		}
		var left plan
		left.Game = p.Game
		for _, o := range p.Ops {
			if _, bad := r.Failed[o.Rel]; bad {
				left.Ops = append(left.Ops, o)
			}
		}
		r2, err := elevate(data, left)
		if err != nil {
			return r, nil
		}
		r2.Done = append(r2.Done, r.Done...)
		return r2, nil
	}
	if !canElevate {
		return outcome{}, errors.New("no permission to write to the Brawlhalla folder")
	}
	return elevate(data, p)
}
