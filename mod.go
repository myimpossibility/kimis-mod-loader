package main

// What a mod is, and turning whatever someone drops in into one.
//
// On disk a mod is a folder, and a .kmod is that folder zipped:
//   mod.json            name, author, version, and what it touches
//   patch/<path>        changed shapes for a .swf        (see swf.go)
//   files/<path>        whole pictures for stages and menus
//   stages/<n>.xml      single stages for Dynamic.swz    (see swz.go)
//   preview.png|gif|jpg
//
// KIS's own layer recipe is never copied in, so sharing a mod does not share
// how it was made.

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Patched struct {
	Path   string `json:"path"`
	Shapes int    `json:"shapes"`
}
type Stage struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Base   string `json:"base,omitempty"`
	Layout bool   `json:"layout"`
}

// Face is one moving picture of a mod: its frames side by side in one image.
type Face struct {
	File string  `json:"file"`
	Name string  `json:"name"`
	Part string  `json:"part,omitempty"` // the kind of file it was drawn from
	W    int     `json:"w"`
	H    int     `json:"h"`
	N    int     `json:"n"`
	Cols int     `json:"cols"`
	Rest int     `json:"rest"` // the frame to stand still on
	FPS  float64 `json:"fps"`
}

func (f Face) ok() bool {
	return f.W > 0 && f.W <= 1024 && f.H > 0 && f.H <= 1024 && f.N > 0 && f.N <= 64 && f.Cols > 0 && f.Cols <= f.N && f.Rest >= 0 && f.Rest < f.N && f.FPS > 0 && f.FPS <= 60
}

func isWebp(b []byte) bool {
	return len(b) > 16 && len(b) < 4<<20 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}

const maxFaces = 8

type Mod struct {
	KIS        string    `json:"kis"`
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Author     string    `json:"author"`
	ModVersion string    `json:"modVersion"`
	Note       string    `json:"note"`
	Made       string    `json:"made"`
	Patches    []Patched `json:"patches"`
	Files      []string  `json:"files"`
	Stages     []Stage   `json:"stages"`
	Preview    string    `json:"preview,omitempty"`
	Faces      []Face    `json:"faces"`
	FaceSet    int       `json:"faceSet,omitempty"` // which way of choosing faces made them
	Unnamed    bool      `json:"unnamed,omitempty"` // the player has yet to name it
	Faced      bool      `json:"faced"`             // faces have been made, even if there were none to make
	Colors     []Color   `json:"colors,omitempty"`
	Color      string    `json:"color,omitempty"` // the one in use, when the mod comes in several

	dir  string
	sub  string                     // where the color in use keeps its files, inside dir
	keys map[string]map[string]bool // path -> what in it this mod changes
}

const dynamic = "Dynamic.swz"
const maxFile = 200 << 20
const maxTotal = 800 << 20

var badName = regexp.MustCompile(`[<>:"|?*\\\x00-\x1f]`)
var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\.|$)`)

// safeRel accepts only a plain relative path to something a mod may replace:
// art, in the places the game keeps art.
func safeRel(p string) error {
	if p == "" || len(p) > 200 || badName.MatchString(p) || path.IsAbs(p) || path.Clean(p) != p {
		return errors.New("unsafe file name")
	}
	seg := strings.Split(p, "/")
	for _, s := range seg {
		if s == ".." || s == "." || s == "" || reserved.MatchString(s) || strings.TrimRight(s, ". ") != s {
			return errors.New("unsafe file name")
		}
	}
	top, ext := strings.ToLower(seg[0]), strings.ToLower(path.Ext(p))
	switch {
	case ext == ".swf" && strings.EqualFold(path.Base(p), "BrawlhallaAir.swf"):
		return errors.New("that file is the game itself, not art")
	case ext == ".swf" && (len(seg) == 1 || (len(seg) == 2 && top == "bones")):
		return nil
	case strings.EqualFold(p, dynamic):
		return nil
	case (ext == ".png" || ext == ".jpg" || ext == ".jpeg") && len(seg) > 1 && (top == "mapart" || top == "images"):
		return nil
	}
	return errors.New("not something a mod can replace")
}

var copied = regexp.MustCompile(`(?i)^(.*?\S)\s*-\s*copy(\s*\(\d+\))?(\.\w+)$`)
var numberOnly = regexp.MustCompile(`^\d*$`)
var variant = regexp.MustCompile(`^(.*?\w)\s*\(([^()]*)\)(\.\w+)$`)

// homeOf works out where in the game a dropped file belongs, whatever folder it
// was sitting in, and gives back any "(Dreamland)" it had in its name.
func homeOf(p string) (string, string) {
	p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
	seg := strings.Split(p, "/")
	base, label := seg[len(seg)-1], ""
	ext := strings.ToLower(path.Ext(base))
	if ext == ".swf" || ext == ".swz" {
		if m := copied.FindStringSubmatch(base); m != nil {
			base, label = m[1]+m[3], "#copy"+m[2]
		}
		if m := variant.FindStringSubmatch(base); m != nil {
			base, label = m[1]+m[3], strings.TrimSpace(m[2])
			if numberOnly.MatchString(label) { // a browser's "SFX_1 (3).swf", not a name
				label = "#" + label
			}
		}
	}
	if ext == ".swf" {
		if strings.HasPrefix(strings.ToLower(base), "bones_") {
			return "bones/" + base, label
		}
		return base, label
	}
	if ext == ".swz" {
		return base, label
	}
	for i, s := range seg[:len(seg)-1] {
		if l := strings.ToLower(s); l == "mapart" || l == "images" {
			return strings.Join(seg[i:], "/"), ""
		}
	}
	return "", ""
}

func isPicture(p string, b []byte) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png":
		return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n"))
	case ".jpg", ".jpeg":
		return bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF})
	case ".gif":
		return bytes.HasPrefix(b, []byte("GIF8"))
	}
	return false
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	o := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(o) > 48 {
		o = strings.Trim(o[:48], "-")
	}
	if o == "" || reserved.MatchString(o) {
		o = "mod-" + sum([]byte(s))[:8]
	}
	return o
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

type dropped struct {
	path string
	data []byte
}

func unzip(b []byte) ([]dropped, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("this file is damaged or is not a mod")
	}
	var out []dropped
	total := 0
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if len(out) > 4000 {
			return nil, errors.New("too many files in there to be one mod")
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		d, err := io.ReadAll(io.LimitReader(r, maxFile+1))
		r.Close()
		if err != nil {
			return nil, errors.New("this file is damaged")
		}
		if total += len(d); len(d) > maxFile || total > maxTotal {
			return nil, errors.New("too big to be a Brawlhalla mod")
		}
		out = append(out, dropped{strings.ReplaceAll(f.Name, "\\", "/"), d})
	}
	return out, nil
}

// ---- importing ----

// Import takes a drop and adds whatever mods are in it to the library.
func (e *Engine) Import(files []dropped) ([]string, []string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var added, notes []string
	var loose []dropped
	var firstErr error
	fail := func(what string, err error) {
		if firstErr == nil {
			firstErr = err
		} else {
			if what != "" {
				what += ": "
			}
			notes = append(notes, what+err.Error())
		}
	}
	keep := func(m *Mod, out map[string][]byte, named bool, n []string) {
		if id := e.place(m, named, out); id != "" {
			added = append(added, id)
			return
		}
		if err := e.saveMod(m, out); err != nil {
			fail(m.Name, err)
			return
		}
		added = append(added, m.ID)
		notes = append(notes, n...)
	}
	split := func(label string, fs []dropped) {
		for _, f := range fs {
			if path.Base(f.path) == "mod.json" { // it says for itself what it is
				m, n, err := e.importOne(label, fs)
				if err != nil {
					fail(label, err)
					return
				}
				added = append(added, m.ID)
				notes = append(notes, n...)
				return
			}
		}
		bs := bundles(fs)
		if len(bs) == 0 {
			fail(label, errors.New("nothing in there replaces a Brawlhalla file"))
		}
		for _, b := range bs {
			if !b.named && label != "" && len(bs) == 1 {
				b.name, b.named = label, true
			}
			var m *Mod
			var out map[string][]byte
			var n []string
			var err error
			if b.colors != nil {
				m, out, n, err = e.importColors(b)
			} else {
				m, out, n, err = e.readRaw(b.files, &Mod{Name: b.name}, nil)
			}
			if err != nil {
				fail(b.name, err)
				continue
			}
			keep(m, out, b.named, n)
		}
	}
	for _, f := range files {
		x := strings.ToLower(path.Ext(f.path))
		if x == ".kmod" || x == ".zip" {
			in, err := unzip(f.data)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", path.Base(f.path), err)
				}
				continue
			}
			split(strings.TrimSuffix(path.Base(f.path), path.Ext(f.path)), in)
		} else {
			loose = append(loose, f)
		}
	}
	if len(loose) > 0 {
		split("", loose)
	}
	if len(added) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	if firstErr != nil {
		notes = append(notes, firstErr.Error())
	}
	return added, notes, nil
}

func (e *Engine) importOne(label string, fs []dropped) (*Mod, []string, error) {
	var meta []byte
	root := ""
	for _, f := range fs {
		if path.Base(f.path) == "mod.json" && (meta == nil || len(f.path) < len(root)+8) {
			meta, root = f.data, strings.TrimSuffix(f.path, "mod.json")
		}
	}
	var head struct {
		KIS     string          `json:"kis"`
		Version int             `json:"version"`
		Name    string          `json:"name"`
		Author  string          `json:"author"`
		Note    string          `json:"note"`
		Made    string          `json:"made"`
		Stages  json.RawMessage `json:"stages"` // a list in ours, name-to-XML in KIS's
	}
	var given map[string]string
	if meta != nil {
		if json.Unmarshal(meta, &head) != nil || head.KIS != "mod" {
			return nil, nil, errors.New("this is not a mod made with KIS")
		}
		if head.Version > 3 {
			return nil, nil, errors.New("this mod needs a newer version of the loader")
		}
		if head.Version >= 2 {
			var in []dropped
			for _, f := range fs {
				if strings.HasPrefix(f.path, root) {
					in = append(in, dropped{strings.TrimPrefix(f.path, root), f.data})
				}
			}
			m, err := e.importPacked(meta, in)
			return m, nil, err
		}
		json.Unmarshal(head.Stages, &given)
	}

	m, out, notes, err := e.readRaw(fs, &Mod{Name: head.Name, Note: head.Note, Author: head.Author, Made: head.Made}, given)
	if err != nil {
		return nil, nil, err
	}
	if m.Name == "" {
		m.Name = clip(label, 48)
	}
	if id := e.place(m, m.Name != "", out); id != "" {
		return e.mods[id], notes, nil
	}
	return m, notes, e.saveMod(m, out)
}

// readRaw compares a pile of game files with the game's own and keeps what differs.
func (e *Engine) readRaw(fs []dropped, head *Mod, given map[string]string) (*Mod, map[string][]byte, []string, error) {
	if e.st.Game == "" {
		return nil, nil, nil, errors.New("find your Brawlhalla folder first, so this can be compared with the game's own files")
	}
	m := &Mod{KIS: "mod", Version: 2, Note: clip(head.Note, 400), Author: clip(head.Author, 40), Made: head.Made, ModVersion: "1.0"}
	if m.Made == "" {
		m.Made = time.Now().UTC().Format(time.RFC3339)
	}
	out := map[string][]byte{}
	from := map[string]string{} // target -> the dropped file it came from
	seen := map[string]string{}
	var notes []string
	var firstErr error
	skipped := 0
	fail := func(p string, err error) {
		if firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", path.Base(p), err)
		}
	}
	sort.SliceStable(fs, func(i, j int) bool { return len(fs[i].path) < len(fs[j].path) })
	var preview dropped
	for _, f := range fs {
		b := strings.ToLower(path.Base(f.path))
		if isPicture(f.path, f.data) && len(f.data) < 12<<20 && (strings.HasPrefix(b, "preview.") || (strings.HasSuffix(b, ".gif") && preview.data == nil)) {
			preview = f
		}
	}
	for _, f := range fs {
		if len(f.data) > maxFile {
			return nil, nil, nil, errors.New("too big to be a Brawlhalla mod")
		}
		to, _ := homeOf(f.path)
		if to == "" || safeRel(to) != nil {
			if x := strings.ToLower(path.Ext(f.path)); (x == ".swf" || x == ".swz" || x == ".png" || x == ".jpg") && f.path != preview.path {
				skipped++
			}
			continue
		}
		to = e.locate(to)
		k := strings.ToLower(to)
		if h, ok := seen[k]; ok {
			if h != sum(f.data) {
				return nil, nil, nil, fmt.Errorf("there are two different versions of %s in there (%s and %s). Drop in one mod at a time",
					path.Base(to), path.Base(from[k]), path.Base(f.path))
			}
			continue
		}
		seen[k], from[k] = sum(f.data), f.path
		if k == strings.ToLower(dynamic) {
			if err := e.importStages(m, out, f.data, given); err != nil {
				fail(f.path, err)
			}
			continue
		}
		if isPicture(f.path, f.data) {
			m.Files = append(m.Files, to)
			out["files/"+to] = f.data
			continue
		}
		if strings.ToLower(path.Ext(to)) != ".swf" {
			fail(f.path, errors.New("the picture is damaged"))
			continue
		}
		base, ok, err := e.vanilla(to)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok {
			fail(f.path, errors.New("Brawlhalla has no file by that name"))
			continue
		}
		bs, err := parseSwf(base)
		if err != nil {
			fail(f.path, err)
			continue
		}
		ms, err := parseSwf(f.data)
		if err != nil {
			fail(f.path, err)
			continue
		}
		p, err := diffSwf(bs, ms)
		if err != nil {
			fail(f.path, err)
			continue
		}
		m.Patches = append(m.Patches, Patched{to, len(p.changes)})
		out["patch/"+to] = p.encode()
	}
	if len(m.Patches)+len(m.Files)+len(m.Stages) == 0 {
		if firstErr != nil {
			return nil, nil, nil, firstErr
		}
		return nil, nil, nil, errors.New("nothing in there replaces a Brawlhalla file")
	}
	if firstErr != nil {
		notes = append(notes, "Left out "+firstErr.Error()+".")
	}
	if skipped > 0 {
		notes = append(notes, fmt.Sprintf("Left out %d file(s) that have no place in the game.", skipped))
	}
	m.Name = clip(head.Name, 48)
	if preview.data != nil {
		m.Preview = "preview" + strings.ToLower(path.Ext(preview.path))
		out[m.Preview] = preview.data
	}
	return m, out, notes, nil
}

func (e *Engine) importStages(m *Mod, out map[string][]byte, arc []byte, given map[string]string) error {
	van, key, err := e.vanillaStages()
	if err != nil {
		return err
	}
	at := map[string][]byte{}
	for _, x := range van {
		if n := levelName(x); n != "" {
			at[n] = x
		}
	}
	got := map[string][]byte{}
	if len(given) > 0 {
		for n, x := range given {
			got[n] = []byte(x)
		}
	} else {
		theirs, err := readSwz(arc, key)
		if err != nil {
			return errOtherVersion
		}
		if len(theirs) != len(van) {
			return errOtherVersion
		}
		for i, x := range theirs {
			if bytes.Equal(x, van[i]) {
				continue
			}
			n := levelName(x)
			if n == "" || n != levelName(van[i]) {
				return errOtherVersion
			}
			got[n] = x
		}
	}
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		b, ok := at[n]
		if !ok || levelName(got[n]) != n {
			return fmt.Errorf("Brawlhalla has no stage called %s", n)
		}
		f := fmt.Sprintf("stages/%d.xml", len(m.Stages))
		l1, ok1 := layoutOf(b)
		l2, ok2 := layoutOf(got[n])
		m.Stages = append(m.Stages, Stage{Name: n, File: f, Base: sum(b), Layout: !ok1 || !ok2 || l1 != l2})
		out[f] = got[n]
	}
	if len(names) == 0 {
		return errors.New("identical to the game's own file")
	}
	return nil
}

func parseMod(meta []byte) (*Mod, error) {
	m := &Mod{}
	if json.Unmarshal(meta, m) != nil || m.KIS != "mod" || (m.Version != 2 && m.Version != 3) || (m.Version == 3) != (len(m.Colors) > 0) || len(m.Colors) > maxColors || m.ID != slug(m.ID) || strings.TrimSpace(m.Name) == "" {
		return nil, errors.New("this mod file is damaged")
	}
	if m.Faces == nil {
		m.Faces = []Face{}
	}
	m.Name, m.Author, m.Note, m.ModVersion = clip(m.Name, 48), clip(m.Author, 40), clip(m.Note, 400), clip(m.ModVersion, 16)
	return m, nil
}

// importPacked checks a .kmod piece by piece; it may have come from anyone.
func (e *Engine) importPacked(meta []byte, fs []dropped) (*Mod, error) {
	m, err := parseMod(meta)
	if err != nil {
		return nil, err
	}
	in, out := map[string][]byte{}, map[string][]byte{}
	for _, f := range fs {
		in[f.path] = f.data
	}
	art := func(sub string, ps []Patched, files []string) error {
		for i, p := range ps {
			d, ok := in[sub+"patch/"+p.Path]
			if !ok || safeRel(p.Path) != nil || !strings.EqualFold(path.Ext(p.Path), ".swf") {
				return errors.New("this mod file is damaged")
			}
			q, err := decodePatch(d)
			if err != nil {
				return err
			}
			ps[i].Shapes = len(q.changes)
			out[sub+"patch/"+p.Path] = d
		}
		for _, p := range files {
			d, ok := in[sub+"files/"+p]
			if !ok || safeRel(p) != nil || !isPicture(p, d) {
				return errors.New("this mod file is damaged")
			}
			out[sub+"files/"+p] = d
		}
		return nil
	}
	looks := func(sub string, was []Face) []Face {
		faces := []Face{}
		for _, f := range was {
			if d := in[sub+f.File]; f.ok() && isWebp(d) && len(faces) < maxFaces {
				f.File, f.Name = fmt.Sprintf("faces/%d.webp", len(faces)), clip(f.Name, 48)
				out[sub+f.File] = d
				faces = append(faces, f)
			}
		}
		return faces
	}
	if err := art("", m.Patches, m.Files); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range m.Colors {
		c := &m.Colors[i]
		c.Name = clip(c.Name, 32)
		if c.Name == "" || seen[c.slug()] || len(c.Patches)+len(c.Files) == 0 {
			return nil, errors.New("this mod file is damaged")
		}
		seen[c.slug()] = true
		if err := art(c.sub(), c.Patches, c.Files); err != nil {
			return nil, err
		}
		c.Hex, c.Faces = cleanHex(c.Hex), looks(c.sub(), c.Faces)
		c.Faced = len(c.Faces) > 0
	}
	for i := range m.Stages {
		s := &m.Stages[i]
		d, ok := in[s.File]
		if !ok || levelName(d) != s.Name {
			return nil, errors.New("this mod file is damaged")
		}
		s.File = fmt.Sprintf("stages/%d.xml", i)
		out[s.File] = d
		// the badge is worked out here when it can be, not taken on trust
		if van, _, err := e.vanillaStages(); err == nil {
			for _, x := range van {
				if levelName(x) == s.Name {
					a, ok1 := layoutOf(x)
					b, ok2 := layoutOf(d)
					s.Layout = !ok1 || !ok2 || a != b
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("this mod is empty")
	}
	m.Faces = looks("", m.Faces)
	m.Faced = len(m.Faces) > 0
	if m.Preview != "" {
		d := in[m.Preview]
		if !isPicture(m.Preview, d) || len(d) > 12<<20 {
			m.Preview = ""
		} else {
			m.Preview = "preview" + strings.ToLower(path.Ext(m.Preview))
			out[m.Preview] = d
		}
	}
	return m, e.saveMod(m, out)
}

// ---- the library ----

func (e *Engine) modDir(id string) string { return filepath.Join(e.data, "mods", id) }

func (e *Engine) saveMod(m *Mod, files map[string][]byte) error {
	if m.Files == nil {
		m.Files = []string{}
	}
	if m.Patches == nil {
		m.Patches = []Patched{}
	}
	if m.Stages == nil {
		m.Stages = []Stage{}
	}
	if m.Faces == nil {
		m.Faces = []Face{}
	}
	tmp := e.modDir(".new-" + m.ID)
	os.RemoveAll(tmp)
	for p, d := range files {
		if err := writeFile(filepath.Join(tmp, filepath.FromSlash(p)), d); err != nil {
			return err
		}
	}
	j, _ := json.MarshalIndent(m, "", " ")
	if err := writeFile(filepath.Join(tmp, "mod.json"), j); err != nil {
		return err
	}
	os.RemoveAll(e.modDir(m.ID))
	if err := os.Rename(tmp, e.modDir(m.ID)); err != nil {
		return err
	}
	if has(e.st.Applied, m.ID) { // a newer copy of something already in the game
		e.st.Partial = true
		if err := e.save(); err != nil {
			return err
		}
	}
	return e.loadMods()
}

func (e *Engine) loadMods() error {
	e.mods = map[string]*Mod{}
	ds, _ := os.ReadDir(filepath.Join(e.data, "mods"))
	for _, d := range ds {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		dir := e.modDir(d.Name())
		j, err := os.ReadFile(filepath.Join(dir, "mod.json"))
		if err != nil {
			continue
		}
		m, err := parseMod(j)
		if err != nil || m.ID != d.Name() {
			continue
		}
		m.dir, m.keys = dir, map[string]map[string]bool{}
		m.freshen()
		m.wear(e.st.Colors[m.ID])
		add := func(p, k string) {
			p = strings.ToLower(p)
			if m.keys[p] == nil {
				m.keys[p] = map[string]bool{}
			}
			m.keys[p][k] = true
		}
		for _, p := range m.Patches {
			if q, err := m.patch(p.Path); err == nil {
				for _, c := range q.changes {
					add(p.Path, fmt.Sprint(c.id))
				}
			}
		}
		for _, p := range m.Files {
			add(p, "*")
		}
		for _, s := range m.Stages {
			add(dynamic, s.Name)
		}
		e.mods[m.ID] = m
	}
	return nil
}

func (m *Mod) patch(p string) (*patch, error) {
	b, err := os.ReadFile(m.at("patch/" + p))
	if err != nil {
		return nil, err
	}
	return decodePatch(b)
}

// pack zips a mod for sharing.
func (m *Mod) pack() ([]byte, error) {
	var o bytes.Buffer
	z := zip.NewWriter(&o)
	names := []string{"mod.json"}
	add := func(sub string, ps []Patched, files []string, faces []Face) {
		for _, p := range ps {
			names = append(names, sub+"patch/"+p.Path)
		}
		for _, p := range files {
			names = append(names, sub+"files/"+p)
		}
		for _, f := range faces {
			names = append(names, sub+f.File)
		}
	}
	if len(m.Colors) == 0 {
		add("", m.Patches, m.Files, m.Faces)
	}
	for _, c := range m.Colors {
		add(c.sub(), c.Patches, c.Files, c.Faces)
	}
	for _, s := range m.Stages {
		names = append(names, s.File)
	}
	if m.Preview != "" {
		names = append(names, m.Preview)
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(m.dir, filepath.FromSlash(n)))
		if err != nil {
			return nil, err
		}
		w, _ := z.Create(n)
		w.Write(b)
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return o.Bytes(), nil
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	t := p + ".tmp~"
	if err := os.WriteFile(t, b, 0o644); err != nil {
		os.Remove(t)
		return err
	}
	err := os.Rename(t, p)
	if err != nil { // Windows will not replace a file marked read-only
		os.Chmod(p, 0o644)
		err = os.Rename(t, p)
	}
	if err != nil {
		os.Remove(t)
	}
	return err
}
