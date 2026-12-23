package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func pick(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func applyNow(t *testing.T, e *Engine) *Report { t.Helper(); return on(t, e, e.st.Order...) }

// Dashes of one full set with the weapons of another.
func TestMixAndLoadouts(t *testing.T) {
	e, g := setup(t)
	clean := snap(t, g)
	flag := add(t, e, rwb(t)...)
	dream := add(t, e, dropped{"Dreamland/SFX_1.swf", out(t, "Dreamland/SFX_1 (Dreamland).swf")}, dropped{"Dreamland/bones/Bones_Ahsoka.swf", out(t, "Dreamland/Bones_Ahsoka.swf")})
	t.Log(flag, e.mods[flag].parts(), dream, e.mods[dream].parts())

	// what each looks like alone
	on(t, e, dream)
	dashes := snap(t, g)["SFX_1.swf"]
	on(t, e, flag)
	alone := snap(t, g)
	on(t, e)
	if d := diff(clean, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}

	pick(t, e.Toggle(flag, true))
	pick(t, e.SetPart(dream, "Dashes", true, true))
	if strings.Join(e.st.Off[flag], ",") != "Dashes" || strings.Join(e.st.Off[dream], ",") != "Dodges & chasedodges" {
		t.Fatal(e.st.Off)
	}
	for _, m := range e.meets(e.st.Order, e.st.Off) {
		if m.Count > 0 {
			t.Fatal("still overlap", m)
		}
	}
	applyNow(t, e)
	now := snap(t, g)
	if now["SFX_1.swf"] != dashes || now["Gfx_Weapons_Sets.swf"] != alone["Gfx_Weapons_Sets.swf"] || now["bones/Bones_Ahsoka.swf"] != clean["bones/Bones_Ahsoka.swf"] && !has(e.mods[flag].parts(), "Dodges & chasedodges") {
		t.Fatal("the mix is wrong")
	}
	pick(t, e.SaveLoadout("Mixed", "", false))
	if err := e.SaveLoadout("mixed", "", false); err == nil {
		t.Fatal("two of the same name")
	}

	// the choice outlives the program and a mod's new name
	to, err := e.Rename(dream, "Sleepy")
	pick(t, err)
	if e, err = openEngine(e.data); err != nil {
		t.Fatal(err)
	}
	if !e.same(e.look(), e.st.Loadouts[0].Look) || !has(e.st.Loadouts[0].Order, to) || len(e.st.Off[to]) != 1 || len(e.st.WoreOff[to]) != 1 {
		t.Fatal(e.st)
	}

	// nothing at all, and back
	_, err = e.UseLoadout("")
	pick(t, err)
	applyNow(t, e)
	if d := diff(clean, snap(t, g)); len(d) > 0 {
		t.Fatal(d)
	}
	gone, err := e.UseLoadout("MIXED")
	pick(t, err)
	applyNow(t, e)
	if d := diff(now, snap(t, g)); len(d) > 0 || len(gone) > 0 {
		t.Fatal(d, gone)
	}

	// leaving out the last part is switching off; switching on is all of it
	pick(t, e.SetPart(to, "Dashes", false, false))
	if has(e.st.Order, to) || e.st.Off[to] != nil {
		t.Fatal(e.st)
	}
	pick(t, e.Toggle(to, true))
	if e.st.Off[to] != nil {
		t.Fatal(e.st.Off)
	}
	if e.same(e.look(), e.st.Loadouts[0].Look) {
		t.Fatal("not the same any more")
	}
	if e.SetPart(to, "Maps", true, false) == nil {
		t.Fatal("it has no maps")
	}

	// a deleted mod is passed over and named
	_, err = e.UseLoadout("")
	pick(t, err)
	applyNow(t, e)
	pick(t, e.Remove(to))
	gone, err = e.UseLoadout("Mixed")
	pick(t, err)
	if len(gone) != 1 || len(e.st.Order) != 1 {
		t.Fatal(gone, e.st.Order)
	}
	pick(t, e.SaveLoadout("Other", "Mixed", true))
	pick(t, e.DeleteLoadout("Other"))
	if len(e.st.Loadouts) != 0 {
		t.Fatal(e.st.Loadouts)
	}
}

// After a patch, what was in the game goes back, and what has been chosen
// since but not applied is left waiting.
func TestRestoreAfterPatch(t *testing.T) {
	e, g := setup(t)
	flag := add(t, e, rwb(t)...)
	pick(t, e.Toggle(flag, true))
	pick(t, e.SetPart(flag, "Dashes", false, false))
	applyNow(t, e)
	want := snap(t, g)
	for _, f := range []string{"Gfx_Weapons_Sets.swf", "SFX_HitReacts.swf"} {
		if _, ok := e.st.Installed[f]; ok {
			pick(t, writeFile(filepath.Join(g, f), must(t, "Brawlhalla/"+f)))
		}
	}
	if !e.updated() || glance(e.data) == nil || !glance(e.data).updated() {
		t.Fatal("not noticed")
	}
	pick(t, e.Toggle(flag, false))
	if _, err := e.Restore(); err != nil {
		t.Fatal(err)
	}
	if d := diff(want, snap(t, g)); len(d) > 0 || e.updated() {
		t.Fatal(d)
	}
	if len(e.st.Order) != 0 || len(e.st.Applied) != 1 || len(e.st.Off) != 0 {
		t.Fatal(e.st)
	}
}

func TestSteam(t *testing.T) {
	d := t.TempDir()
	g := filepath.Join(d, "common", "Brawlhalla")
	if steamBusy(g) || !steamDone(g) {
		t.Fatal("not Steam's")
	}
	for _, c := range []struct {
		f          string
		busy, done bool
	}{{"4", false, true}, {"6", false, false}, {"1026", false, false}, {"1048582", true, false}, {"518", false, false}, {"4194566", true, false}} {
		os.WriteFile(filepath.Join(d, "appmanifest_291550.acf"), []byte("\"AppState\"\n{\n\t\"StateFlags\"\t\t\""+c.f+"\"\n}"), 0o644)
		if steamBusy(g) != c.busy || steamDone(g) != c.done {
			t.Fatal(c)
		}
	}
}

func TestLinks(t *testing.T) {
	for s, want := range map[string]string{
		"kimismods://get/dash-jump-animations":                 "dash-jump-animations|",
		"kimismods://get/dash-jump-animations/":                "dash-jump-animations|",
		"KIMISMODS://GET/Dash?color=Red":                       "dash|Red",
		"kimismods:get/dash?color=Sky%20Blue":                  "dash|Sky Blue",
		"kimismods://get/../../x":                              "",
		"kimismods://get/dash?url=https://evil.example/a":      "",
		"kimismods://get/dash?color=a&x=1":                     "",
		"kimismods://get/dash\" --commit x":                    "",
		"kimismods://run/dash":                                 "",
		"kimismods://get/" + strings.Repeat("a", 90):           "",
		"https://example.com/kimismods://get/dash":             "",
		"kimismods://get/dash?color=" + strings.Repeat("%", 4): "",
	} {
		l, err := parseLink(s)
		got := ""
		if err == nil {
			got = l.ID + "|" + l.Color
		}
		if got != want {
			t.Errorf("%s: %q", s, got)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.7.1", "0.7.0", true}, {"0.10.0", "0.9.9", true}, {"1.0", "0.9.9", true}, {"0.7.0", "0.7.0", false}, {"0.6.9", "0.7.0", false}, {"0.8-beta", "0.7.0", false}, {"", "0.7.0", false}, {"0.7", "0.7.0", false}} {
		if newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

// A real swap: this program, built twice, the second time as a newer version.
func TestSelfUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	e, _ := setup(t)
	d := t.TempDir()
	next := filepath.Join(d, "next")
	src := t.TempDir()
	if b, err := exec.Command("sh", "-c", "cp -r *.go go.mod ui '"+src+"' && cd '"+src+"' && rm -f *_test.go && sed -i 's/^const version = .*/const version = \"99.1.0\"/' main.go && go build -o '"+next+"' .").CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	good, _ := os.ReadFile(next)
	serve, rel := good, Release{KML: "loader", Version: "99.1.0", URL: "x/Loader.exe", Sha256: sum(good)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loader.json":
			json.NewEncoder(w).Encode(rel)
		case "/x/Loader.exe":
			w.Write(serve)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	e.st.Catalogue = srv.URL + "/catalogue.json"
	exe := filepath.Join(d, "Loader.exe")
	os.WriteFile(exe, []byte("old"), 0o755)
	r, err := e.checkUpdate()
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	kept := func(why string) {
		t.Helper()
		if err := installUpdate(r, exe); err == nil {
			t.Fatal("took it: " + why)
		} else {
			t.Log(why, "->", err)
		}
		if b, _ := os.ReadFile(exe); string(b) != "old" {
			t.Fatal("changed: " + why)
		}
		if fs, _ := os.ReadDir(d); len(fs) != 2 {
			t.Fatal("left something behind", fs)
		}
	}
	serve = append([]byte{}, good...)
	serve[len(serve)/2] ^= 1
	kept("altered download")
	serve = []byte("not a program")
	r.Sha256 = sum(serve)
	kept("cannot run")
	serve = []byte("#!/bin/sh\nexit 0\n")
	r.Sha256 = sum(serve)
	kept("does not answer")
	serve, r.Sha256 = good, sum(good)
	r.Version = "99.2.0"
	kept("says another version")
	r.Version = "99.1.0"
	pick(t, installUpdate(r, exe))
	if b, _ := os.ReadFile(exe); sum(b) != sum(good) {
		t.Fatal("not in place")
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
		t.Fatal("no way back")
	}
	rel.Version = version
	if r, err := e.checkUpdate(); r != nil || err != nil {
		t.Fatal("offered itself", r, err)
	}
	rel.Version, rel.URL = "99.1.0", "http://example.com/x.exe"
	r, _ = e.checkUpdate()
	if err := installUpdate(r, exe); err == nil {
		t.Fatal("took it over plain http")
	}
}
