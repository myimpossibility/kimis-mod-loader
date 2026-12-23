package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) (*Engine, string) {
	g, d := filepath.Join(t.TempDir(), "Brawlhalla"), t.TempDir()
	put := func(p string, b []byte) {
		if err := writeFile(filepath.Join(g, p), b); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"BrawlhallaAir.swf", "Dynamic.swz", "SFX_1.swf", "Gfx_Weapons_Sets.swf", "SFX_HitReacts.swf", "bones/Bones_Ahsoka.swf"} {
		put(f, must(t, "Brawlhalla/"+f))
	}
	put("Brawlhalla.exe", []byte("x"))
	put("mapArt/Backgrounds/BG_Brawlhaven.jpg", []byte("\xff\xd8\xfforiginal"))
	put("mapArt/Brawlhaven/Platform_BH1.png", []byte("\x89PNG\r\n\x1a\noriginal"))
	t.Setenv("KML_GAME", g)
	t.Setenv("KML_DATA", d)
	e, err := openEngine(d)
	if err != nil {
		t.Fatal(err)
	}
	return e, g
}

func snap(t *testing.T, g string) map[string]string {
	o := map[string]string{}
	filepath.Walk(g, func(p string, i os.FileInfo, _ error) error {
		if !i.IsDir() {
			b, _ := os.ReadFile(p)
			r, _ := filepath.Rel(g, p)
			o[filepath.ToSlash(r)] = sum(b)
		}
		return nil
	})
	return o
}
func diff(a, b map[string]string) (o []string) {
	for k := range a {
		if a[k] != b[k] {
			o = append(o, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			o = append(o, "+"+k)
		}
	}
	return
}
func add(t *testing.T, e *Engine, fs ...dropped) string {
	ids, notes, err := e.Import(fs)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(ids, notes)
	return ids[0]
}
func on(t *testing.T, e *Engine, ids ...string) *Report {
	r, err := e.Apply(ids)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func out(t *testing.T, p string) []byte { return must(t, "KIS Output/"+p) }

func rwb(t *testing.T) []dropped {
	var o []dropped
	for _, f := range []string{"Gfx_Weapons_Sets.swf", "SFX_1.swf", "mapArt/Backgrounds/BG_Brawlhaven.jpg", "mapArt/Brawlhaven/Platform_BH1.png"} {
		o = append(o, dropped{"REDWHITEBLUE/" + f, out(t, "REDWHITEBLUE/"+f)})
	}
	return o
}

func TestInstallCombineRestore(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	a := add(t, e, rwb(t)...)
	b := add(t, e, dropped{"Dreamland/Bones_Ahsoka.swf", out(t, "Dreamland/Bones_Ahsoka.swf")}, dropped{"Dreamland/SFX_1 (Dreamland).swf", out(t, "Dreamland/SFX_1 (Dreamland).swf")}, dropped{"Dreamland/x.gif", []byte("GIF89a")})
	if e.mods[a].Name != "REDWHITEBLUE" || e.mods[b].Name != "Dreamland" || e.mods[b].Preview != "preview.gif" {
		t.Fatal("names", e.mods[a].Name, e.mods[b].Name, e.mods[b].Preview)
	}
	r := on(t, e, a, b)
	t.Logf("%+v %+v", r, e.meets([]string{a, b}, nil))
	if len(r.Failed) > 0 || r.Files != 5 {
		t.Fatal(r)
	}
	// the overlap went to the later mod, and shapes only the first changes are still there
	va, _ := parseSwf(must(t, "Brawlhalla/SFX_1.swf"))
	nb, _ := os.ReadFile(filepath.Join(g, "SFX_1.swf"))
	ns, err := parseSwf(nb)
	if err != nil {
		t.Fatal(err)
	}
	pa, _ := e.mods[a].patch("SFX_1.swf")
	pb, _ := e.mods[b].patch("SFX_1.swf")
	got, err := diffSwf(va, ns)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]change{}
	for _, p := range []*patch{pa, pb} {
		for _, c := range p.changes {
			want[c.id] = c
		}
	}
	if len(got.changes) != len(want) {
		t.Fatal("changes", len(got.changes), len(want))
	}
	ids := map[int]bool{}
	for _, c := range got.changes {
		w := want[c.id]
		if len(w.uses) != len(c.uses) {
			t.Fatal("bitmaps", c.id)
		}
		for i := range c.uses {
			if !bytes.Equal(w.uses[i].body[2:], c.uses[i].body[2:]) || ids[c.uses[i].id] {
				t.Fatal("wrong picture on shape", c.id)
			}
			ids[c.uses[i].id] = true
		}
	}
	t.Logf("SFX_1: %d + %d shapes -> %d together", len(pa.changes), len(pb.changes), len(want))
	// turning one off leaves the other exactly as if it had been alone
	on(t, e, a)
	one := snap(t, g)
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal("not restored", d)
	}
	if len(e.st.Installed) != 0 {
		t.Fatal("still tracked")
	}
	on(t, e, a)
	if d := diff(one, snap(t, g)); len(d) > 0 {
		t.Fatal("not the same alone", d)
	}
}

func TestStages(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	van, key, err := e.vanillaStages()
	if err != nil {
		t.Fatal(err)
	}
	var ix []int
	for i, x := range van {
		if levelName(x) != "" && bytes.Contains(x, []byte("<HardCollision")) {
			ix = append(ix, i)
		}
	}
	mk := func(i int, from, to string) []byte {
		o := append([][]byte{}, van...)
		o[i] = bytes.Replace(o[i], []byte(from), []byte(to), 1)
		return writeSwz(o, key)
	}
	// one as a whole archive, one the way KIS saves it, with the XML beside it
	a := add(t, e, dropped{"Moved/Dynamic.swz", mk(ix[0], "<HardCollision", `<HardCollision X="1" Y1="0" Y2="9"/><HardCollision`)})
	art := bytes.Replace(van[ix[1]], []byte("<CameraBounds"), []byte("<!-- kis --><CameraBounds"), 1)
	mj, _ := json.Marshal(map[string]any{"kis": "mod", "version": 1, "name": "Art stage", "recipe": map[string]string{"secret": "how it was made"}, "stages": map[string]string{levelName(van[ix[1]]): string(art)}})
	b := add(t, e, dropped{"K/mod.json", mj}, dropped{"K/files/Dynamic.swz", []byte("stale archive from an old patch")})
	if !e.mods[a].layout() || e.mods[b].layout() {
		t.Fatal("layout badge", e.mods[a].layout(), e.mods[b].layout())
	}
	if m := e.meets([]string{a, b}, nil); len(m) != 1 || m[0].Count != 0 {
		t.Fatal(m)
	}
	r := on(t, e, a, b)
	nb, _ := os.ReadFile(filepath.Join(g, dynamic))
	got, err := readSwz(nb, key)
	if err != nil || len(got) != len(van) {
		t.Fatal(err)
	}
	n := 0
	for i := range got {
		if !bytes.Equal(got[i], van[i]) {
			n++
		}
	}
	if n != 2 || !bytes.Equal(got[ix[1]], art) {
		t.Fatal("stages changed", n, r)
	}
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
	pk, _ := e.mods[b].pack()
	if bytes.Contains(pk, []byte("recipe")) || bytes.Contains(pk, []byte("secret")) {
		t.Fatal("recipe leaked")
	}
}

// A patch lands while mods are installed: Steam writes new originals.
func TestGameUpdate(t *testing.T) {
	e, g := setup(t)
	a := add(t, e, rwb(t)...)
	on(t, e, a)
	if e.updated() {
		t.Fatal("says updated too soon")
	}
	s, _ := parseSwf(must(t, "Brawlhalla/SFX_1.swf"))
	p, _ := e.mods[a].patch("SFX_1.swf")
	// the update redraws one shape the mod touches
	redrawn := p.changes[0].id
	var orig tag
	for _, x := range s.tags {
		if defineCodes[x.code] && x.id() == redrawn {
			orig = x
		}
	}
	// moved well away, so it is no longer the same shape
	nb := append([]byte(nil), orig.body...)
	n := nb[2] >> 3
	for i := range nb[3 : 3+n/2] {
		nb[3+i] = 0
	}
	fresh, _ := buildSwf(s, map[int]change{redrawn: {id: redrawn, code: orig.code, body: nb}})
	writeFile(filepath.Join(g, "SFX_1.swf"), fresh)
	if !e.updated() {
		t.Fatal("missed the update")
	}
	r := on(t, e, a)
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "different in this version") {
		t.Fatal(r)
	}
	on(t, e)
	b, _ := os.ReadFile(filepath.Join(g, "SFX_1.swf"))
	if sum(b) != sum(fresh) {
		t.Fatal("restored a file from the old patch")
	}
	// and an update while mods are off the books must not bring the old one back
	on(t, e, a)
	writeFile(filepath.Join(g, "SFX_1.swf"), fresh)
	on(t, e)
	b, _ = os.ReadFile(filepath.Join(g, "SFX_1.swf"))
	if sum(b) != sum(fresh) {
		t.Fatal("overwrote the new patch")
	}
}

func TestCrashHalfway(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	a := add(t, e, rwb(t)...)
	on(t, e, a)
	mid, _ := json.Marshal(e.st)
	b := add(t, e, dropped{"D/SFX_1.swf", out(t, "Dreamland/SFX_1 (Dreamland).swf")})
	// simulate: files written, but the final record was not saved
	blocked := e.st.Installed["SFX_1.swf"].Outs[0]
	on(t, e, a, b)
	now := e.st.Installed["SFX_1.swf"].Outs[0]
	json.Unmarshal(mid, &e.st)
	e.st.Installed["SFX_1.swf"].Outs = []string{blocked, now}
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
}

// The player already has someone else's mod in the file.
func TestReplacesOldMod(t *testing.T) {
	vanB := must(t, "Brawlhalla/SFX_1.swf")
	van, _ := parseSwf(vanB)
	for _, old := range []string{"Dreamland/SFX_1 (Dreamland).swf", "SFX_1 (Crimson Scroll, Dash Jump Animations).swf", "Cyan/SFX_1.swf"} {
		for _, how := range []string{"kmod", "raw"} {
			maker, _ := setup(t)
			id := add(t, maker, dropped{"Red/SFX_1.swf", out(t, "Red/SFX_1.swf")})
			pk, _ := maker.mods[id].pack()

			e, g := setup(t)
			writeFile(filepath.Join(g, "SFX_1.swf"), out(t, old))
			before := snap(t, g)
			in := dropped{"red.kmod", pk}
			if how == "raw" {
				in = dropped{"Red/SFX_1.swf", out(t, "Red/SFX_1.swf")}
			}
			id = add(t, e, in)
			r := on(t, e, id)
			if len(r.Failed) > 0 || r.Files != 1 {
				t.Fatal(old, how, r)
			}
			b, _ := os.ReadFile(filepath.Join(g, "SFX_1.swf"))
			s, err := parseSwf(b)
			if err != nil {
				t.Fatal(err)
			}
			got := map[int]tag{}
			for _, x := range s.tags {
				if defineCodes[x.code] {
					got[x.id()] = x
				}
			}
			p, _ := maker.mods[slug("Red")].patch("SFX_1.swf")
			for _, c := range p.changes {
				if x := got[c.id]; x.code != c.code || !bytes.Equal(x.body, c.body) {
					t.Fatal(old, how, "shape still shows the old mod", c.id)
				}
			}
			on(t, e, id) // again, from our own install
			on(t, e)
			if d := diff(before, snap(t, g)); len(d) > 0 {
				t.Fatal(old, how, "not put back", d)
			}
			// Steam verify while it is on: the clean file becomes the original
			on(t, e, id)
			writeFile(filepath.Join(g, "SFX_1.swf"), vanB)
			on(t, e, id)
			on(t, e)
			b, _ = os.ReadFile(filepath.Join(g, "SFX_1.swf"))
			if !bytes.Equal(b, vanB) {
				t.Fatal("verify did not stick")
			}
			t.Log(old, how, len(r.Notes))
		}
	}
	_ = van
	// a file that only shares its name must not be scribbled on
	w, _ := parseSwf(must(t, "Brawlhalla/Gfx_Weapons_Sets.swf"))
	m, _ := parseSwf(out(t, "Red/SFX_1.swf"))
	p, _ := diffSwf(van, m)
	if ch, lost := p.retarget(w); len(ch) > lost {
		t.Fatal("matched an unrelated file", len(ch), lost)
	} else {
		t.Log("unrelated file:", len(ch), "matched", lost, "left alone")
	}
}

func TestShareAndCatalogue(t *testing.T) {
	e, _ := setup(t)
	a := add(t, e, append(rwb(t), dropped{"REDWHITEBLUE/gifs/a.gif", []byte("GIF89a....")})...)
	if _, err := e.Share(Details{a, "Red White Blue", "Kimi", "1.2", "note"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(shareDir())))
	defer srv.Close()
	// a different player, with nothing but the catalogue address
	p, g := setup(t)
	p.st.Catalogue = srv.URL + "/catalogue.json"
	c, err := p.fetchCatalogue()
	if err != nil || len(c.Mods) != 1 {
		t.Fatal(err, c)
	}
	t.Logf("%+v", c.Mods[0])
	id, err := p.download(c.Mods[0])
	if err != nil {
		t.Fatal(err)
	}
	if m := p.mods[id]; m.Name != "Red White Blue" || m.Preview == "" {
		t.Fatal(m)
	}
	r := on(t, p, id)
	if len(r.Failed) > 0 || r.Files != 4 {
		t.Fatal(r)
	}
	b, _ := os.ReadFile(filepath.Join(g, "mapArt/Backgrounds/BG_Brawlhaven.jpg"))
	if !bytes.Equal(b, out(t, "REDWHITEBLUE/mapArt/Backgrounds/BG_Brawlhaven.jpg")) {
		t.Fatal("picture")
	}
	c.Mods[0].Sha256 = strings.Repeat("0", 64)
	if _, err := p.download(c.Mods[0]); err == nil {
		t.Fatal("took a tampered download")
	}
}

func TestHostile(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	for _, p := range []string{"../x.swf", "mapArt/../../x.png", "C:/x.swf", "/x.swf", "steam_api.dll", "Brawlhalla.exe", "BrawlhallaAir.swf", "brawlhallaair.SWF", "mapArt/x.png:evil", "mapArt/con.png", `mapArt\..\x.png`, "Game.swz", "mapArt/a. /x.png", "META-INF/x.png", "BrawlhallaAir.swf ", "mapArt/x.png/"} {
		if safeRel(p) == nil {
			t.Error("allowed", p)
		}
	}
	z := func(m map[string]string) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for n, d := range m {
			f, _ := w.Create(n)
			f.Write([]byte(d))
		}
		w.Close()
		return b.Bytes()
	}
	for n, m := range map[string]map[string]string{
		"exe":      {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","files":["Brawlhalla.exe"]}`, "files/Brawlhalla.exe": "MZ"},
		"climb":    {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","files":["mapArt/../../a.png"]}`, "files/mapArt/../../a.png": "\x89PNG\r\n\x1a\n"},
		"id":       {"mod.json": `{"kis":"mod","version":2,"id":"../../a","name":"a","files":[]}`},
		"disguise": {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","files":["mapArt/a.png"]}`, "files/mapArt/a.png": "MZ not a picture"},
		"code":     {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","patches":[{"path":"SFX_1.swf"}]}`, "patch/SFX_1.swf": string((&patch{[]change{{id: 1, code: 82, body: []byte("abcd")}}}).encode())},
		"stage":    {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","stages":[{"name":"X","file":"mod.json"}]}`},
		"notkis":   {"mod.json": `{"hello":1}`},
		"random":   {"readme.txt": "hi"},
		"short":    {"mod.json": `{"kis":"mod","version":2,"id":"a","name":"a","patches":[{"path":"SFX_1.swf"}]}`, "patch/SFX_1.swf": "KMP1\xff\xff\xff\xff"},
	} {
		if ids, _, err := e.Import([]dropped{{n + ".kmod", z(m)}}); err == nil {
			t.Error("accepted", n, ids)
		} else {
			t.Log(n, "->", err)
		}
	}
	// a swf from another tool that carries code: refused or stripped, never installed
	s, _ := parseSwf(must(t, "Brawlhalla/SFX_1.swf"))
	kis, _ := parseSwf(out(t, "REDWHITEBLUE/SFX_1.swf"))
	var body bytes.Buffer
	body.Write(kis.head)
	for _, x := range kis.tags {
		if x.code == 0 {
			body.Write(longTag(82, []byte("\x01\x00\x00\x00evil\x00code")))
		}
		body.Write(x.raw)
	}
	raw := append([]byte{'F', 'W', 'S', kis.sig[3], 0, 0, 0, 0}, body.Bytes()...)
	id := add(t, e, dropped{"SFX_1.swf", raw})
	on(t, e, id)
	nb, _ := os.ReadFile(filepath.Join(g, "SFX_1.swf"))
	ns, _ := parseSwf(nb)
	n0, n1 := 0, 0
	for _, x := range s.tags {
		if x.code == 82 {
			n0++
		}
	}
	for _, x := range ns.tags {
		if x.code == 82 {
			n1++
		}
		if bytes.Contains(x.body, []byte("evil")) {
			t.Fatal("code got in")
		}
	}
	if n0 != n1 {
		t.Fatal("code tags", n0, n1)
	}
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
}

// Two mods that change different shapes in the same file must both show.
func TestTrueMix(t *testing.T) {
	e, g := setup(t)
	van, _ := parseSwf(must(t, "Brawlhalla/SFX_1.swf"))
	part := func(f string, odd int) ([]byte, map[int]change) {
		m, _ := parseSwf(out(t, f))
		p, _ := diffSwf(van, m)
		ch := map[int]change{}
		for i, c := range p.changes {
			if i%2 == odd {
				ch[c.id] = c
			}
		}
		b, err := buildSwf(van, ch)
		if err != nil {
			t.Fatal(err)
		}
		return b, ch
	}
	fa, ca := part("REDWHITEBLUE/SFX_1.swf", 0)
	fb, all := part("Dreamland/SFX_1 (Dreamland).swf", 1)
	cb := map[int]change{}
	for id, c := range all {
		if _, ok := ca[id]; !ok {
			cb[id] = c
		}
	}
	fb, _ = buildSwf(van, cb)
	a, b := add(t, e, dropped{"A/SFX_1.swf", fa}), add(t, e, dropped{"B/SFX_1.swf", fb})
	if m := e.meets([]string{a, b}, nil); len(m) != 1 || m[0].Count != 0 {
		t.Fatal(m)
	}
	on(t, e, a, b)
	x, _ := os.ReadFile(filepath.Join(g, "SFX_1.swf"))
	os.WriteFile("/tmp/mix.swf", x, 0o644)
	s, _ := parseSwf(x)
	got, err := diffSwf(van, s)
	if err != nil || len(got.changes) != len(ca)+len(cb) {
		t.Fatal(err, len(got.changes), len(ca), len(cb))
	}
	for _, c := range got.changes {
		w, ok := ca[c.id]
		if !ok {
			w = cb[c.id]
		}
		for i := range w.uses {
			if !bytes.Equal(w.uses[i].body[2:], c.uses[i].body[2:]) {
				t.Fatal("picture swapped between mods on shape", c.id)
			}
		}
	}
	t.Logf("%d + %d shapes, all present", len(ca), len(cb))
}

func TestFaces(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	id := add(t, e, dropped{"Red/Gfx_Weapons_Sets.swf", out(t, "Red/Gfx_Weapons_Sets.swf")})
	b, ids, err := e.Art(id, "", "Gfx_Weapons_Sets.swf")
	if err != nil || len(ids) != 97 {
		t.Fatal(err, len(ids))
	}
	if _, err := parseSwf(b); err != nil {
		t.Fatal(err)
	}
	w := func(c byte) []byte { return append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), c, c, c) }
	f := Face{Name: "x", W: 480, H: 300, N: 1, Cols: 1, FPS: 1}
	if err := e.SetFaces(id, "", "", []Face{f, f}, [][]byte{w(1), w(2)}); err != nil {
		t.Fatal(err)
	}
	if e.SetFaces(id, "", "", []Face{f}, [][]byte{[]byte("MZ this is not a picture")}) == nil {
		t.Fatal("took a non-picture")
	}
	if err := e.AddFace(id, "", Face{Name: "y", W: 480, H: 300, N: 1, Cols: 1, FPS: 1}, w(2)); err != nil || e.mods[id].Faces[0].Name != "y" {
		t.Fatal(err)
	}
	if e.st.Partial || len(diff(before, snap(t, g))) > 0 {
		t.Fatal("making a face touched the game")
	}
	pk, err := e.mods[id].pack()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := setup(t)
	id2 := add(t, p, dropped{"a.kmod", pk})
	m := p.mods[id2]
	got, _ := os.ReadFile(filepath.Join(m.dir, "faces", "0.webp"))
	if len(m.Faces) != 3 || !m.Faced || !bytes.Equal(got, w(2)) {
		t.Fatal("faces did not travel", m.Faces)
	}
}

func TestColors(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	pack := func(sub, base, what string, cs ...string) (o []dropped) {
		for _, c := range cs {
			f := base + ".swf"
			if base == "Bones_Ahsoka" {
				f = "bones/" + f
			}
			o = append(o, dropped{"Free Pack/" + sub + "/" + base + " (" + c + " " + what + ").swf", out(t, c+"/"+f)})
		}
		return
	}
	cs := []string{"Orange", "Red", "Black", "Cyan"}
	all := append(pack("Weapons", "Gfx_Weapons_Sets", "Skyforged Weapons", cs...), pack("Dashes", "SFX_1", "Dash Jump Animations", cs...)...)
	all = append(all, pack("Dodges", "Bones_Ahsoka", "Dodges & Chasedodges", cs...)...)
	ids, notes, err := e.Import(all) // the whole folder at once
	if err != nil || len(ids) != 3 {
		t.Fatal(ids, notes, err)
	}
	m := e.mods["skyforged-weapons"]
	if m == nil || m.Name != "Skyforged Weapons" || len(m.Colors) != 4 || m.Color != "Red" || m.Colors[3].Name != "Black" {
		t.Fatalf("%+v", ids)
	}
	if ms := e.meets(ids, nil); len(ms) != 0 {
		t.Fatal(ms)
	}
	if err := e.SetColor(m.ID, "Cyan"); err != nil {
		t.Fatal(err)
	}
	if e.SetColor(m.ID, "Plaid") == nil {
		t.Fatal("took a color it has not got")
	}
	on(t, e, ids...)
	same := func(c string) {
		t.Helper()
		v, _ := parseSwf(must(t, "Brawlhalla/Gfx_Weapons_Sets.swf"))
		b, _ := os.ReadFile(filepath.Join(g, "Gfx_Weapons_Sets.swf"))
		x, _ := parseSwf(b)
		y, _ := parseSwf(out(t, c+"/Gfx_Weapons_Sets.swf"))
		p, err1 := diffSwf(v, x)
		q, err2 := diffSwf(v, y)
		if err1 != nil || err2 != nil || !bytes.Equal(p.encode(), q.encode()) {
			t.Fatal("not", c, err1, err2)
		}
	}
	same("Cyan")
	if e.st.Wore[m.ID] != "Cyan" {
		t.Fatal(e.st.Wore)
	}
	e.SetColor(m.ID, "Orange")
	on(t, e, ids...)
	same("Orange")
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
	// faces belong to one color, and everything travels
	w := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), 1, 2, 3)
	for _, c := range cs {
		if err := e.SetFaces(m.ID, c, "#123456", []Face{{Name: c, W: 48, H: 30, N: 1, Cols: 1, FPS: 1}}, [][]byte{w}); err != nil {
			t.Fatal(err)
		}
	}
	m = e.mods[m.ID]
	if m.Color != "Orange" || m.Faces[0].Name != "Orange" || !m.Faced {
		t.Fatal(m.Color, m.Faces, m.Faced)
	}
	if _, err := e.Share(Details{m.ID, "Skyforged Weapons", "Kimi", "1.0", ""}); err != nil {
		t.Fatal(err)
	}
	pk, _ := e.mods[m.ID].pack()
	p, g2 := setup(t)
	id := add(t, p, dropped{"x.kmod", pk})
	n := p.mods[id]
	if len(n.Colors) != 4 || n.Color != "Red" || !n.Faced || n.Author != "Kimi" {
		t.Fatalf("%+v", n)
	}
	p.SetColor(id, "Cyan")
	on(t, p, id)
	g = g2
	same("Cyan")
	// a restart keeps the choice
	r, err := openEngine(p.data)
	if err != nil || r.mods[id].Color != "Cyan" {
		t.Fatal(err)
	}
	// folders named by color, each holding a full set
	var full []dropped
	for _, c := range cs {
		full = append(full, dropped{"Set/" + c + "/SFX_1.swf", out(t, c+"/SFX_1.swf")}, dropped{"Set/" + c + "/bones/Bones_Ahsoka.swf", out(t, c+"/bones/Bones_Ahsoka.swf")})
	}
	id = add(t, e, full...)
	if s := e.mods[id]; s.Name != "Set" || len(s.Colors) != 4 || len(s.Patches) != 2 {
		t.Fatalf("%+v", s)
	}
}

func TestParts(t *testing.T) {
	for p, want := range map[string]string{"SFX_1.swf": "Dashes", "SFX_HitReacts.swf": "Hit effects", "bones/Bones_Ahsoka.swf": "Dodges & chasedodges", "Gfx_Weapons_Sets.swf": "Weapons",
		"bones/Bones_Sword.swf": "Weapons", "SFX_KO.swf": "KO effects", "SFX_Pistols.swf": "Signatures", "Gfx_Egyptian.swf": "Skins", "mapArt/Brawlhaven/x.png": "Maps", "Dynamic.swz": "Maps", "UI_1.swf": "Menus"} {
		if g := partOf(p); g != want {
			t.Error(p, g, want)
		}
	}
	e, _ := setup(t)
	id := add(t, e, rwb(t)...)
	if g := strings.Join(e.mods[id].parts(), "|"); g != "Dashes|Weapons|Maps" {
		t.Fatal(g)
	}
	if b, err := e.Original("SFX_1.swf"); err != nil || !bytes.Equal(b, must(t, "Brawlhalla/SFX_1.swf")) {
		t.Fatal(err)
	}
	if _, err := e.Original("../state.json"); err == nil {
		t.Fatal("read outside the game")
	}
}

// Every mod for the same game file, dropped in at once.
func TestManyAtOnce(t *testing.T) {
	e, g := setup(t)
	before := snap(t, g)
	red, cy, spot, kan := out(t, "Red/SFX_1.swf"), out(t, "Cyan/SFX_1.swf"), out(t, "Dreamland/SFX_1 (Dreamland).swf"), out(t, "SFX_1 (Crimson Scroll, Dash Jump Animations).swf")
	name := func(ids []string) (o []string) {
		for _, id := range ids {
			n := e.mods[id].Name
			if e.mods[id].Unnamed {
				n += "?"
			}
			o = append(o, n)
		}
		return
	}
	in := func(want string, fs ...dropped) []string {
		t.Helper()
		ids, notes, err := e.Import(fs)
		if err != nil {
			t.Fatal(err, notes)
		}
		if g := strings.Join(name(ids), "|"); g != want {
			t.Fatalf("got %q want %q", g, want)
		}
		return ids
	}
	in("The Spot|Neon Kanji, Dash Jump Animations|Dreamland", dropped{"SFX_1 (The Spot).swf", spot}, dropped{"SFX_1 (Neon Kanji, Dash Jump Animations).swf", kan}, dropped{"Bones_Ahsoka (Dreamland).swf", out(t, "Dreamland/Bones_Ahsoka.swf")})
	// no name: each is kept apart and waits to be given one
	a := in("Dashes?", dropped{"SFX_1.swf", red})
	b := in("Dashes 2?", dropped{"SFX_1.swf", cy})
	in("Dashes?", dropped{"SFX_1.swf", red}) // the very same one again
	in("Dashes 3?|Dashes 4?", dropped{"SFX_1 (3).swf", spot}, dropped{"SFX_1 - Copy.swf", kan})
	if len(e.mods) != 7 {
		t.Fatal(len(e.mods))
	}
	// a file for a mod that is there already, but another part of it
	in("Dreamland, Dashes", dropped{"SFX_1 (Dreamland).swf", spot})
	// folders, each a mod; colors still fold together
	in("Set A|Set B", dropped{"All/Set A/SFX_1.swf", red}, dropped{"All/Set A/bones/Bones_Ahsoka.swf", out(t, "Red/bones/Bones_Ahsoka.swf")}, dropped{"All/Set B/SFX_1.swf", cy})
	in("Dash|Galaxy Dash", dropped{"SFX_1 (Red Dash).swf", red}, dropped{"SFX_1 (Light Blue Dash).swf", cy}, dropped{"SFX_1 (Galaxy Dash).swf", spot})
	if c := e.mods["dash"].Colors; len(c) != 2 {
		t.Fatal(c)
	}
	// renaming, while it is on and in the game
	for _, id := range []string{a[0], b[0]} {
		if err := e.Toggle(id, true); err != nil {
			t.Fatal(err)
		}
	}
	on(t, e, e.st.Order...)
	id, err := e.Rename(b[0], "Ocean Dashes")
	if err != nil || id != "ocean-dashes" || e.mods[b[0]] != nil || e.mods[id].Unnamed || !has(e.st.Order, id) || !has(e.st.Applied, id) {
		t.Fatal(id, err, e.st.Order, e.st.Applied)
	}
	if _, err := e.Rename(id, "the spot"); err == nil {
		t.Fatal("two mods with one name")
	}
	if _, err := e.Rename(id, "  "); err == nil {
		t.Fatal("no name")
	}
	on(t, e, e.st.Order...)
	on(t, e)
	if d := diff(before, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
}

func TestFreshFaces(t *testing.T) {
	m := &Mod{Patches: []Patched{{"SFX_1.swf", 5}}, Faced: true, Faces: []Face{{File: "faces/0.webp", Name: "Jump Dust"}}}
	if m.freshen(); m.Faced {
		t.Fatal("kept an odd face")
	}
	m.setFaces(m.Faces)
	if m.freshen(); !m.Faced {
		t.Fatal("asks for ever")
	}
	m = &Mod{Patches: []Patched{{"SFX_1.swf", 5}}, Faced: true, Faces: []Face{{File: "faces/0a1b2c3d4e5f.webp", Name: "Jump Dust"}}}
	if m.freshen(); !m.Faced {
		t.Fatal("threw away a chosen face")
	}
}
