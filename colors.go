package main

// One mod in several colors. Each color keeps its own patches, pictures and
// faces under colors/<name>/, and the mod takes on the one that is chosen, so
// everything that installs or compares mods sees an ordinary mod.

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Color struct {
	Name    string    `json:"name"`
	Hex     string    `json:"hex"`
	Patches []Patched `json:"patches"`
	Files   []string  `json:"files"`
	Faces   []Face    `json:"faces"`
	Faced   bool      `json:"faced"`
}

const maxColors = 40

func (c Color) slug() string { return slug(c.Name) }
func (c Color) sub() string  { return "colors/" + c.slug() + "/" }

// at is where one of the mod's own files is, in the color it is wearing.
func (m *Mod) at(p string) string { return filepath.Join(m.dir, filepath.FromSlash(m.sub+p)) }

func (m *Mod) wear(name string) {
	if len(m.Colors) == 0 {
		return
	}
	i := 0
	for k, c := range m.Colors {
		if c.Name == name {
			i = k
		}
	}
	c := m.Colors[i]
	m.Color, m.sub = c.Name, c.sub()
	m.Patches, m.Files, m.Faces = c.Patches, c.Files, c.Faces
	m.Faced = true
	for _, c := range m.Colors {
		m.Faced = m.Faced && c.Faced
	}
}

// in gives the mod as it would be in another color.
func (m *Mod) in(name string) *Mod {
	o := *m
	if name != "" {
		o.wear(name)
	}
	return &o
}

// record puts the mod into the form that is saved: colors hold the art, and
// which one is in use is the player's business, not the mod's.
func (m *Mod) record() *Mod {
	if len(m.Colors) == 0 {
		return m
	}
	o := *m
	o.Patches, o.Files, o.Faces, o.Color, o.Faced = []Patched{}, []string{}, []Face{}, "", false
	return &o
}

// setFaces changes the faces of the color in use.
func (m *Mod) setFaces(f []Face) {
	m.Faces = f
	if len(m.Colors) == 0 {
		m.Faced = true
		return
	}
	for i := range m.Colors {
		if m.Colors[i].Name == m.Color {
			m.Colors[i].Faces, m.Colors[i].Faced = f, true
		}
	}
	m.wear(m.Color)
}

func (e *Engine) SetColor(id, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return errors.New("that mod is not in your library")
	}
	for _, c := range m.Colors {
		if c.Name == name {
			if e.st.Colors == nil {
				e.st.Colors = map[string]string{}
			}
			e.st.Colors[id] = name
			if err := e.save(); err != nil {
				return err
			}
			return e.loadMods()
		}
	}
	return errors.New("it does not come in that color")
}

// ---- telling colors apart ----

var hexes = []struct{ name, hex string }{
	{"red", "#ff2e3e"}, {"orange", "#ff8a1e"}, {"gold", "#e8b13a"}, {"yellow", "#ffe03c"}, {"green", "#2fe85f"},
	{"cyan", "#33f0ff"}, {"blue", "#2f4bff"}, {"purple", "#b02cff"}, {"pink", "#ff5fd0"}, {"brown", "#8a5a34"},
	{"white", "#ffffff"}, {"gray", "#8a8a92"}, {"grey", "#8a8a92"}, {"black", "#17171b"},
}

func known(name string) (int, string) {
	for i, h := range hexes {
		if strings.EqualFold(h.name, strings.TrimSpace(name)) {
			return i, h.hex
		}
	}
	return len(hexes), ""
}

var hexRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func cleanHex(h string) string {
	if h = strings.ToLower(h); hexRe.MatchString(h) {
		return h
	}
	return ""
}

type colorSet struct {
	name   string
	colors map[string][]dropped
}

// colorSets looks for the same game files arriving more than once under
// different names: "SFX_1 (Red Dashes).swf" beside "SFX_1 (Blue Dashes).swf",
// or Red/SFX_1.swf beside Blue/SFX_1.swf. What it cannot place comes back.
func colorSets(label string, fs []dropped) ([]colorSet, []dropped) {
	for _, f := range fs {
		if path.Base(f.path) == "mod.json" {
			return nil, fs
		}
	}
	type item struct {
		f       dropped
		to, key string
		folder  bool
	}
	var items []item
	count := map[string]int{}
	for _, f := range fs {
		to, lab := homeOf(f.path)
		if to == "" || safeRel(to) != nil || strings.EqualFold(to, dynamic) {
			continue
		}
		it := item{f: f, to: strings.ToLower(to), key: lab}
		if lab == "" {
			// the nearest folder that is not one of the game's
			d := strings.Split(strings.Trim(strings.TrimSuffix(f.path, path.Base(f.path)), "/"), "/")
			for i, s := range d {
				if l := strings.ToLower(s); l == "bones" || l == "mapart" || l == "images" {
					d = d[:i]
					break
				}
			}
			if len(d) > 0 {
				it.key, it.folder = d[len(d)-1], true
			}
		}
		if it.key == "" {
			return nil, fs
		}
		items = append(items, it)
		count[it.to]++
	}
	top := 0
	for _, n := range count {
		if n > top {
			top = n
		}
	}
	if top < 2 {
		return nil, fs
	}
	group := func(its []item) (map[string][]dropped, bool) {
		g, has := map[string][]dropped{}, map[string]map[string]bool{}
		for _, it := range its {
			if has[it.key] == nil {
				has[it.key] = map[string]bool{}
			}
			if has[it.key][it.to] {
				return nil, false
			}
			has[it.key][it.to] = true
			g[it.key] = append(g[it.key], it.f)
		}
		n := -1
		for _, h := range has {
			if n >= 0 && len(h) != n {
				return nil, false
			}
			n = len(h)
		}
		tos := map[string]bool{}
		for _, it := range its {
			tos[it.to] = true
		}
		return g, len(g) > 1 && len(g) <= maxColors && len(tos) == n
	}
	if g, ok := group(items); ok {
		return []colorSet{nameSet(label, g)}, nil
	}
	// several sets at once, each its own file: weapons, dashes and dodges
	by := map[string][]item{}
	for _, it := range items {
		if it.folder {
			return nil, fs
		}
		by[it.to] = append(by[it.to], it)
	}
	var out []colorSet
	var tos []string
	for to := range by {
		tos = append(tos, to)
	}
	sort.Strings(tos)
	for _, to := range tos {
		g, ok := group(by[to])
		if !ok {
			return nil, fs
		}
		out = append(out, nameSet("", g))
	}
	return out, nil
}

// nameSet splits "Red Skyforged Weapons" and "Blue Skyforged Weapons" into the
// mod's name and the names of its colors.
func nameSet(label string, g map[string][]dropped) colorSet {
	var ks [][]string
	for k := range g {
		ks = append(ks, strings.Fields(k))
	}
	same := func(at func(w []string, i int) string) int {
		for n := 0; ; n++ {
			for _, w := range ks {
				if n >= len(w)-1 || !strings.EqualFold(at(w, n), at(ks[0], n)) {
					return n
				}
			}
		}
	}
	end := same(func(w []string, i int) string { return w[len(w)-1-i] })
	front := 0
	if end == 0 {
		front = same(func(w []string, i int) string { return w[i] })
	}
	name := strings.Join(append(append([]string{}, ks[0][:front]...), ks[0][len(ks[0])-end:]...), " ")
	if name == "" {
		name = label
	}
	if name == "" {
		name = "Colors"
	}
	s := colorSet{name: name, colors: map[string][]dropped{}}
	for k, f := range g {
		w := strings.Fields(k)
		s.colors[clip(strings.Join(w[front:len(w)-end], " "), 32)] = f
	}
	return s
}

func (e *Engine) importColors(s colorSet) (*Mod, []string, error) {
	m := &Mod{KIS: "mod", Version: 3, Name: clip(s.name, 48), ModVersion: "1.0", Made: time.Now().UTC().Format(time.RFC3339)}
	m.ID = slug(m.Name)
	var names, notes []string
	for n := range s.colors {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, _ := known(names[i])
		b, _ := known(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	out, used := map[string][]byte{}, map[string]bool{}
	for _, n := range names {
		one, files, more, err := e.readRaw(n, s.colors[n], &Mod{Name: n}, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", n, err)
		}
		c := Color{Name: n, Patches: one.Patches, Files: one.Files, Faces: []Face{}}
		if used[c.slug()] {
			return nil, nil, fmt.Errorf("two of the colors are called %s", n)
		}
		used[c.slug()] = true
		_, c.Hex = known(n)
		if c.Files == nil {
			c.Files = []string{}
		}
		if c.Patches == nil {
			c.Patches = []Patched{}
		}
		for p, d := range files {
			if !strings.HasPrefix(p, "preview") {
				out[c.sub()+p] = d
			}
		}
		m.Colors = append(m.Colors, c)
		notes = append(notes, more...)
	}
	return m, notes, e.saveMod(m, out)
}
