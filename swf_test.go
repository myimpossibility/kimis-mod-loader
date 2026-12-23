package main

import (
	"bytes"
	"os"
	"testing"
)

const up = "/mnt/user-data/uploads/"

func must(t *testing.T, p string) []byte {
	b, err := os.ReadFile(up + p)
	if err != nil {
		t.Skip("real game files not here")
	}
	return b
}
func ps(t *testing.T, b []byte) *swf {
	s, err := parseSwf(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// One mod applied to vanilla must equal KIS's own output, tag for tag.
func TestSingleModMatchesKIS(t *testing.T) {
	for _, c := range [][2]string{
		{"Brawlhalla/SFX_1.swf", "KIS Output/Dreamland/SFX_1 (Dreamland).swf"},
		{"Brawlhalla/SFX_1.swf", "KIS Output/REDWHITEBLUE/SFX_1.swf"},
		{"Brawlhalla/Gfx_Weapons_Sets.swf", "KIS Output/REDWHITEBLUE/Gfx_Weapons_Sets.swf"},
		{"Brawlhalla/Gfx_Weapons_Sets.swf", "KIS Output/Red/Gfx_Weapons_Sets.swf"},
		{"Brawlhalla/SFX_HitReacts.swf", "KIS Output/Dreamland/SFX_HitReacts.swf"},
		{"Brawlhalla/bones/Bones_Ahsoka.swf", "KIS Output/True Iridescence/bones/Bones_Ahsoka.swf"},
	} {
		base, mod := ps(t, must(t, c[0])), ps(t, must(t, c[1]))
		p, err := diffSwf(base, mod)
		if err != nil {
			t.Fatal(c, err)
		}
		enc := p.encode()
		p, err = decodePatch(enc)
		if err != nil {
			t.Fatal(err)
		}
		ch, lost := p.retarget(base)
		if lost > 0 {
			t.Fatal("lost", lost)
		}
		out, err := buildSwf(base, ch)
		if err != nil {
			t.Fatal(err)
		}
		// ids given to added bitmaps may differ, so compare a second diff through the same path
		got := ps(t, out)
		if len(got.tags) != len(mod.tags) {
			t.Fatal("tag count", len(got.tags), len(mod.tags))
		}
		same := 0
		for i := range got.tags {
			a, b := got.tags[i], mod.tags[i]
			if a.code != b.code || len(a.body) != len(b.body) {
				t.Fatal("tag differs", i, a.code, b.code)
			}
			x, y := append([]byte(nil), a.body...), append([]byte(nil), b.body...)
			if bitmapCodes[a.code] {
				x, y = x[2:], y[2:]
			}
			if r, ok := bitmapRefs(a.code, a.body); ok {
				for _, o := range r {
					x[o], x[o+1], y[o], y[o+1] = 0, 0, 0, 0
				}
			}
			if bytes.Equal(x, y) {
				same++
			} else {
				t.Fatal("tag bytes differ", i)
			}
		}
		if len(p.changes) > 0 && len(p.changes[0].uses) > 0 && !looksModded(mod) {
			t.Error("should look modded")
		}
		if looksModded(base) {
			t.Error("vanilla looks modded")
		}
		t.Logf("%s: %d changes, patch %d KB vs file %d KB", c[1], len(p.changes), len(enc)/1024, len(must(t, c[1]))/1024)
	}
}

func TestSwz(t *testing.T) {
	air, dyn := must(t, "Brawlhalla/BrawlhallaAir.swf"), must(t, "Brawlhalla/Dynamic.swz")
	k, err := findSwzKey(air, dyn)
	if err != nil {
		t.Fatal(err)
	}
	e, err := readSwz(dyn, k)
	if err != nil {
		t.Fatal(err)
	}
	names, dup, noLayout := map[string]int{}, 0, 0
	for _, x := range e {
		n := levelName(x)
		if n == "" {
			continue
		}
		if names[n]++; names[n] == 2 {
			dup++
			t.Log("duplicate", n)
		}
		if _, ok := layoutOf(x); !ok {
			noLayout++
			t.Log("layout unreadable", n)
		}
	}
	back, err := readSwz(writeSwz(e, k), k)
	if err != nil || len(back) != len(e) {
		t.Fatal("round trip", err)
	}
	for i := range e {
		if !bytes.Equal(e[i], back[i]) {
			t.Fatal("entry", i)
		}
	}
	t.Logf("key %d, %d entries, %d stages, %d dup", k, len(e), len(names), dup)
}
