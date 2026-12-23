package main

// One mod in several colors. Each color keeps its own patches, pictures and
// faces under colors/<name>/, and the mod takes on the one that is chosen, so
// everything that installs or compares mods sees an ordinary mod.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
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
	FaceSet int       `json:"faceSet,omitempty"`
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
		m.Faced, m.FaceSet = true, faceSet
		return
	}
	for i := range m.Colors {
		if m.Colors[i].Name == m.Color {
			m.Colors[i].Faces, m.Colors[i].Faced, m.Colors[i].FaceSet = f, true, faceSet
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

// ---- telling mods apart ----

// bundle is one mod's worth of a drop.
type bundle struct {
	name   string
	named  bool // the name came from the player, not from us
	files  []dropped
	colors map[string][]dropped
}

var shade = regexp.MustCompile(`(?i)^(light|dark|neon|pastel|hot|bright|deep)$`)

// colorIn takes a color off the front or back of a name: "Red Skyforged
// Weapons" is Skyforged Weapons in Red.
func colorIn(name string) (color, rest string) {
	w := strings.Fields(name)
	is := func(s string) bool { _, h := known(s); return h != "" }
	switch n := len(w); {
	case n > 1 && shade.MatchString(w[0]) && is(w[1]):
		return strings.Join(w[:2], " "), strings.Join(w[2:], " ")
	case n > 0 && is(w[0]):
		return w[0], strings.Join(w[1:], " ")
	case n > 1 && is(w[n-1]):
		return w[n-1], strings.Join(w[:n-1], " ")
	}
	return "", name
}

// bundles sorts a drop into mods. A name in brackets says which mod a file
// belongs to, "SFX_1 (The Spot).swf"; without one, the folder it is in does.
// The same mod in several colors comes back as one.
func bundles(fs []dropped) []bundle {
	type item struct {
		f                   dropped
		to, lab, dir, above string
	}
	var items []*item
	var spare []item // previews and the like, which follow their folder
	labels, twice := map[string]map[string]bool{}, map[string]bool{}
	first := map[string]string{}
	for _, f := range fs {
		seg := strings.Split(strings.Trim(strings.ReplaceAll(f.path, "\\", "/"), "/"), "/")
		d := seg[:len(seg)-1]
		for i, s := range d {
			if l := strings.ToLower(s); l == "bones" || l == "mapart" || l == "images" {
				d = d[:i]
				break
			}
		}
		for len(d) > 0 && (strings.EqualFold(d[len(d)-1], "mod") || strings.EqualFold(d[len(d)-1], "files")) {
			d = d[:len(d)-1]
		}
		it := item{f: f, dir: strings.Join(d, "/")}
		if len(d) > 1 {
			it.above = d[len(d)-2]
		}
		to, lab := homeOf(f.path)
		if to == "" || safeRel(to) != nil {
			spare = append(spare, it)
			continue
		}
		it.to, it.lab = strings.ToLower(to), lab
		if labels[it.dir] == nil {
			labels[it.dir] = map[string]bool{}
		}
		if lab != "" {
			labels[it.dir][strings.ToLower(lab)] = true
		}
		k, h := it.dir+"|"+it.to, sum(f.data)
		if was, ok := first[k]; ok && was != h {
			twice[it.dir] = true
		} else {
			first[k] = h
		}
		items = append(items, &it)
	}
	groups, order := map[string]*bundle{}, []string{}
	above, tos, home := map[string]string{}, map[string]map[string]bool{}, map[string]string{}
	for _, it := range items {
		name, key := "", ""
		folder := path.Base(it.dir)
		if it.dir == "" {
			folder = ""
		}
		if it.lab != "" && (it.dir == "" || len(labels[it.dir]) > 1 || twice[it.dir]) {
			name = it.lab
		} else {
			name = folder
		}
		key = strings.ToLower(name)
		if strings.HasPrefix(name, "#") { // told apart, but not named
			key, name = it.dir+key, ""
		}
		g := groups[key]
		if g == nil {
			g = &bundle{name: name, named: name != ""}
			groups[key], tos[key] = g, map[string]bool{}
			order = append(order, key)
			above[key] = it.above
		}
		if _, ok := home[it.dir]; !ok {
			home[it.dir] = key
		}
		g.files = append(g.files, it.f)
		tos[key][it.to] = true
	}
	for _, it := range spare {
		d := it.dir
		for {
			if k, ok := home[d]; ok {
				if g := groups[k]; len(labels[d]) < 2 {
					g.files = append(g.files, it.f)
				}
				break
			}
			i := strings.LastIndex(d, "/") // Dreamland/Gifs/x.gif goes with Dreamland
			if i < 0 {
				break
			}
			d = d[:i]
		}
	}
	// the same thing in several colors
	sets := map[string][]string{}
	for _, k := range order {
		if g := groups[k]; g.named {
			if c, rest := colorIn(g.name); c != "" {
				var t []string
				for x := range tos[k] {
					t = append(t, x)
				}
				sort.Strings(t)
				id := strings.ToLower(rest) + "|" + strings.Join(t, ",")
				sets[id] = append(sets[id], k)
			}
		}
	}
	for _, ks := range sets {
		if len(ks) < 2 || len(ks) > maxColors {
			continue
		}
		b := groups[ks[0]]
		_, rest := colorIn(b.name)
		n := &bundle{name: rest, named: rest != "", colors: map[string][]dropped{}}
		if rest == "" {
			n.name = above[ks[0]]
		}
		for _, k := range ks {
			c, _ := colorIn(groups[k].name)
			n.colors[c] = groups[k].files
			delete(groups, k)
		}
		groups[ks[0]] = n
	}
	var out []bundle
	for _, k := range order {
		if g := groups[k]; g != nil {
			out = append(out, *g)
			delete(groups, k)
		}
	}
	return out
}

func (e *Engine) importColors(b bundle) (*Mod, map[string][]byte, []string, error) {
	m := &Mod{KIS: "mod", Version: 3, Name: clip(b.name, 48), ModVersion: "1.0", Made: time.Now().UTC().Format(time.RFC3339)}
	var names, notes []string
	for n := range b.colors {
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
		one, files, more, err := e.readRaw(b.colors[n], &Mod{Name: n}, nil)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", n, err)
		}
		c := Color{Name: n, Patches: one.Patches, Files: one.Files, Faces: []Face{}}
		if used[c.slug()] {
			return nil, nil, nil, fmt.Errorf("two of the colors are called %s", n)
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
	return m, out, notes, nil
}

// ---- naming ----

// touches lists the game files a mod changes, whichever color it is in.
func (m *Mod) touches() string {
	ps, fs := m.Patches, m.Files
	if len(m.Colors) > 0 {
		ps, fs = m.Colors[0].Patches, m.Colors[0].Files
	}
	var t []string
	for _, p := range ps {
		t = append(t, strings.ToLower(p.Path))
	}
	for _, p := range fs {
		t = append(t, strings.ToLower(p))
	}
	for _, s := range m.Stages {
		t = append(t, "stage:"+s.Name)
	}
	sort.Strings(t)
	return strings.Join(t, "|")
}

func (m *Mod) about() []string { // parts, before the mod is wearing anything
	if len(m.Colors) > 0 {
		return (&Mod{Patches: m.Colors[0].Patches, Files: m.Colors[0].Files}).parts()
	}
	return m.parts()
}

// place finds a new mod its own spot in the library. A mod of the same name
// that changes the same files is a newer copy, and replaces the old one. Any
// other clash gets a name of its own, so nothing already there is lost. If the
// very same mod is there already, its id comes back instead.
func (e *Engine) place(m *Mod, named bool, out map[string][]byte) string {
	what := "Mod"
	if p := m.about(); len(p) == 1 {
		what = p[0]
	}
	if m.Name == "" || !named {
		m.Unnamed = true
		if m.Name == "" {
			m.Name = what
		}
	}
	base := m.Name
	for n := 2; ; n++ {
		m.ID = slug(m.Name)
		was := e.mods[m.ID]
		if was == nil {
			return ""
		}
		if was.touches() == m.touches() {
			if named {
				return ""
			}
			same := true
			for p, d := range out {
				b, err := os.ReadFile(filepath.Join(was.dir, filepath.FromSlash(p)))
				same = same && err == nil && bytes.Equal(b, d)
			}
			if same {
				return was.ID
			}
		} else if named && n == 2 && what != "Mod" {
			base = clip(base, 30) + ", " + what
			m.Name = base
			n--
			what = "Mod"
			continue
		}
		m.Name = fmt.Sprintf("%s %d", clip(base, 44), n)
	}
}

// Rename gives a mod another name. One that has never been shared takes a
// matching id too; a shared one keeps its id, so updates still find it.
func (e *Engine) Rename(id, name string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return "", errors.New("that mod is not in your library")
	}
	if name = clip(name, 48); name == "" {
		return "", errors.New("give it a name")
	}
	for _, o := range e.mods {
		if o != m && strings.EqualFold(o.Name, name) {
			return "", errors.New("another mod already has that name")
		}
	}
	m.Name, m.Unnamed = name, false
	to := slug(name)
	if m.Author != "" || e.mods[to] != nil {
		to = id
	}
	if to != id {
		m.ID = to
		if err := m.saveMeta(); err != nil {
			return "", err
		}
		if err := os.Rename(e.modDir(id), e.modDir(to)); err != nil {
			m.ID = id
			m.saveMeta()
			return "", errors.New("the mod's folder is in use. Try again in a moment")
		}
		for _, l := range [][]string{e.st.Order, e.st.Applied} {
			for i := range l {
				if l[i] == id {
					l[i] = to
				}
			}
		}
		for _, x := range []map[string]string{e.st.Colors, e.st.Wore} {
			if c, ok := x[id]; ok {
				x[to] = c
				delete(x, id)
			}
		}
		if err := e.save(); err != nil {
			return "", err
		}
	} else if err := m.saveMeta(); err != nil {
		return "", err
	}
	return to, e.loadMods()
}
