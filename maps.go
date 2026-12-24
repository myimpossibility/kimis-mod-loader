package main

// Map mod packs. A pack is a shared folder of map art: per-map platform PNGs
// plus a Backgrounds folder. The art alone never says where a piece sits, so
// the loader reads each stage's real layout (camera, background, every piece's
// position and scale) from the player's own Dynamic.swz, and the pack only
// supplies the pictures. Switching a stage copies the pack's art over the
// game's, keeping the originals so it can be put back.

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type MapPack struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// A piece of a stage, in the camera's own world units.
type piece struct {
	File  string  `json:"file"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	FlipX bool    `json:"fx,omitempty"`
	FlipY bool    `json:"fy,omitempty"`
	Rot   float64 `json:"rot,omitempty"`
}
type layout struct {
	Cam    [4]float64 `json:"cam"` // x, y, w, h
	BG     string     `json:"bg"`
	Pieces []piece    `json:"pieces"`
}

// MapCard is one stage ready to show and switch on.
type MapCard struct {
	Map    string   `json:"map"`   // the AssetDir, e.g. Brawlhaven
	Name   string   `json:"name"`  // friendly name
	Packs  []string `json:"packs"` // every pack this exact art is in
	Pack   string   `json:"pack"`  // the pack the art is served from
	Layout layout   `json:"layout"`
	Art    []string `json:"art"` // files to load, relative to the pack
	Active bool     `json:"active"`
}

// the clean stage to preview per map, where "fewest game-mode pieces" guesses wrong
var mapVariant = map[string]string{
	"BP5": "BP52v2", "BP6": "BP6GiantSword1v1", "BP9": "BP9EndTimesTiny",
	"DemonIsland": "FinalRagnarok", "KFP": "SpiritRealm", "StreetFighter": "ScuffleShuffle",
	"Seven": "SmallSeven", "MHA": "Ceiling", "Elysium": "Elysium2",
}
var modeWord = regexp.MustCompile(`(?i)ffa|2v2|3v3|4v4|big|ctf|horde|tutorial|showdown|rumble|` +
	`bombsket|giantsword|endtimes|lavabrawl|ricochet|oneupone|climb|notraps|flipped|wheel|` +
	`buddy|ring|volley|soccer|brawlball|ceiling|catchbomb|colorplat`)
var animTail = regexp.MustCompile(`_?[Aa]nim\.png$`)
var assetDirRe = regexp.MustCompile(`^\s*<LevelDesc\b[^>]*?\bAssetDir="([^"]+)"`)
var pngRe = regexp.MustCompile(`AssetName="([^"/]+\.png)"`)

func assetDir(e []byte) string {
	if m := assetDirRe.FindSubmatch(e); m != nil {
		return string(m[1])
	}
	return ""
}

func fattr(a map[string]string, k string, d float64) float64 {
	if v, ok := a[k]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return d
}
func attrs(s xml.StartElement) map[string]string {
	m := map[string]string{}
	for _, a := range s.Attr {
		m[a.Name.Local] = a.Value
	}
	return m
}

// parseLayout turns one LevelDesc into a layout: camera, background and every
// static piece placed in world units, honouring MovingPlatform wrappers,
// Scale, flips, and skipping holiday and animated-twin art.
func parseLayout(entry []byte) (layout, bool) {
	var lay layout
	skip := map[string]bool{}
	for _, m := range pngRe.FindAllSubmatch(entry, -1) {
		skip[string(m[1])] = true
	}
	d := xml.NewDecoder(bytes.NewReader(entry))
	d.Strict = false
	type tf struct{ tx, ty, sx, sy float64 }
	st := []tf{{0, 0, 1, 1}}
	place := func(a map[string]string, t tf) {
		name := a["AssetName"]
		if !strings.HasSuffix(strings.ToLower(name), ".png") || strings.HasPrefix(name, "../") {
			return
		}
		if b := animTail.ReplaceAllString(name, ".png"); b != name && skip[b] {
			return
		}
		W, H := fattr(a, "W", 0), fattr(a, "H", 0)
		if W == 0 || H == 0 {
			return
		}
		X, Y := fattr(a, "X", 0), fattr(a, "Y", 0)
		x0, x1 := t.tx+X*t.sx, t.tx+(X+W)*t.sx
		y0, y1 := t.ty+Y*t.sy, t.ty+(Y+H)*t.sy
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		lay.Pieces = append(lay.Pieces, piece{File: name, X: x0, Y: y0, W: x1 - x0, H: y1 - y0,
			FlipX: (W < 0) != (t.sx < 0), FlipY: (H < 0) != (t.sy < 0), Rot: fattr(a, "Rotation", 0)})
	}
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return lay, false
		}
		switch e := t.(type) {
		case xml.StartElement:
			a := attrs(e)
			switch e.Name.Local {
			case "CameraBounds":
				lay.Cam = [4]float64{fattr(a, "X", 0), fattr(a, "Y", 0), fattr(a, "W", 0), fattr(a, "H", 0)}
			case "Background":
				if lay.BG == "" {
					lay.BG = a["AssetName"]
				}
			case "Platform", "MovingPlatform":
				if a["Theme"] != "" {
					d.Skip()
					continue
				}
				top := st[len(st)-1]
				sc := fattr(a, "Scale", 1)
				nt := tf{top.tx + fattr(a, "X", 0)*top.sx, top.ty + fattr(a, "Y", 0)*top.sy,
					top.sx * sc * fattr(a, "ScaleX", 1), top.sy * sc * fattr(a, "ScaleY", 1)}
				if a["AssetName"] != "" {
					place(a, top)
				}
				st = append(st, nt)
			case "Asset":
				place(a, st[len(st)-1])
			}
		case xml.EndElement:
			if (e.Name.Local == "Platform" || e.Name.Local == "MovingPlatform") && len(st) > 1 {
				st = st[:len(st)-1]
			}
		}
	}
	return lay, lay.Cam[2] > 0 && len(lay.Pieces) > 0
}

// stageIndex groups the game's own levels by AssetDir.
func (e *Engine) stageIndex() (map[string][][]byte, error) {
	ents, _, err := e.vanillaStages()
	if err != nil {
		return nil, err
	}
	idx := map[string][][]byte{}
	for _, en := range ents {
		if ad := assetDir(en); ad != "" {
			idx[ad] = append(idx[ad], en)
		}
	}
	return idx, nil
}

// bestLevel picks the clean stage to preview for one map.
func bestLevel(mapName string, ents [][]byte) []byte {
	if want := mapVariant[mapName]; want != "" {
		for _, en := range ents {
			if levelName(en) == want {
				return en
			}
		}
	}
	best, bestScore := ents[0], 1<<30
	for _, en := range ents {
		ln := strings.ToLower(levelName(en))
		sc := 0
		if ln == "small"+strings.ToLower(mapName) {
			sc -= 5
		}
		if ln == strings.ToLower(mapName) {
			sc -= 4
		}
		if strings.HasPrefix(ln, "small") {
			sc -= 2
		}
		if modeWord.MatchString(ln) {
			sc += 5
		}
		if sc < bestScore {
			best, bestScore = en, sc
		}
	}
	return best
}

func (e *Engine) mapsDir() string { return filepath.Join(e.data, "maps") }
func (e *Engine) packDir(id string) string {
	return filepath.Join(e.mapsDir(), id)
}

// packArt finds an art file inside a pack: a background from the central
// Backgrounds folder first, a platform from the map's own folder first.
func (e *Engine) packArt(id, mapName, name string) string {
	order := []string{mapName, "Backgrounds"}
	if strings.HasPrefix(name, "BG_") {
		order = []string{"Backgrounds", mapName}
	}
	for _, f := range order {
		p := filepath.Join(e.packDir(id), f, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// cards builds every stage card across the packs, merging identical art.
func (e *Engine) cards() ([]MapCard, error) {
	if len(e.st.MapPacks) == 0 {
		return nil, nil
	}
	idx, err := e.stageIndex()
	if err != nil {
		return nil, err
	}
	active := e.activeStages()
	var cards []MapCard
	byFinger := map[string]int{}
	for _, pk := range e.st.MapPacks {
		dirs, _ := os.ReadDir(e.packDir(pk.ID))
		for _, de := range dirs {
			if !de.IsDir() || de.Name() == "Backgrounds" {
				continue
			}
			mapName := de.Name()
			ents := idx[mapName]
			if len(ents) == 0 {
				continue
			}
			lay, ok := parseLayout(bestLevel(mapName, ents))
			if !ok {
				continue
			}
			art := []string{}
			have := map[string]bool{}
			var finger []string
			keep := lay.Pieces[:0]
			for _, pc := range lay.Pieces {
				if e.packArt(pk.ID, mapName, pc.File) == "" {
					continue
				}
				keep = append(keep, pc)
				if !have[pc.File] {
					have[pc.File] = true
					art = append(art, pc.File)
				}
			}
			lay.Pieces = keep
			if len(lay.Pieces) == 0 {
				continue
			}
			if lay.BG != "" && e.packArt(pk.ID, mapName, lay.BG) != "" && !have[lay.BG] {
				art = append(art, lay.BG)
			}
			for _, a := range art {
				if b, err := os.ReadFile(e.packArt(pk.ID, mapName, a)); err == nil {
					finger = append(finger, sum(b))
				}
			}
			sort.Strings(finger)
			fp := mapName + ":" + sum([]byte(strings.Join(finger, ",")))
			if i, ok := byFinger[fp]; ok { // same art already in another pack
				cards[i].Packs = append(cards[i].Packs, pk.Name)
				continue
			}
			byFinger[fp] = len(cards)
			cards = append(cards, MapCard{Map: mapName, Name: spaceName(mapName), Packs: []string{pk.Name},
				Pack: pk.ID, Layout: lay, Art: art, Active: active[mapName] == fp})
		}
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].Name < cards[j].Name })
	return cards, nil
}

// spaceName turns BigTitansEnd / MiamiDome into friendly text.
func spaceName(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' && (s[i-1] < 'A' || s[i-1] > 'Z') {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// activeStages records which pack's art (by fingerprint) is in the game now.
func (e *Engine) activeStages() map[string]string {
	if e.st.Stages2 == nil {
		return map[string]string{}
	}
	return e.st.Stages2
}

// ApplyStage copies a card's art over the game's mapArt, keeping the first
// originals so the stage can be put back. The game reads it the next time the
// map is entered, so no restart is needed.
func (e *Engine) ApplyStage(mapName, packID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !isGame(e.st.Game) {
		return errors.New("find your Brawlhalla folder first")
	}
	idx, err := e.stageIndex()
	if err != nil {
		return err
	}
	ents := idx[mapName]
	if len(ents) == 0 {
		return errors.New("Brawlhalla has no such stage")
	}
	lay, ok := parseLayout(bestLevel(mapName, ents))
	if !ok {
		return errors.New("that stage's layout could not be read")
	}
	dst := e.gameFile(filepath.Join("mapArt", mapName))
	if _, err := os.Stat(dst); err != nil {
		return errors.New("Brawlhalla has no art folder for that stage")
	}
	back := filepath.Join(e.packDir("originals"), mapName)
	files := append([]string{}, lay.BG)
	for _, pc := range lay.Pieces {
		files = append(files, pc.File)
	}
	var finger []string
	for _, f := range files {
		src := e.packArt(packID, mapName, f)
		if src == "" {
			continue
		}
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		finger = append(finger, sum(b))
		target := filepath.Join(dst, f)
		if cur, err := os.ReadFile(target); err == nil {
			if _, err := os.Stat(filepath.Join(back, f)); err != nil { // keep the true original once
				writeFile(filepath.Join(back, f), cur)
			}
		}
		if err := writeFile(target, b); err != nil {
			return errors.New("Brawlhalla's folder is read-only, so the stage could not be put in. Run the loader as administrator")
		}
	}
	sort.Strings(finger)
	if e.st.Stages2 == nil {
		e.st.Stages2 = map[string]string{}
	}
	e.st.Stages2[mapName] = mapName + ":" + sum([]byte(strings.Join(finger, ",")))
	return e.save()
}

// RestoreStage puts a stage's own art back from the kept originals.
func (e *Engine) RestoreStage(mapName string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	back := filepath.Join(e.packDir("originals"), mapName)
	des, err := os.ReadDir(back)
	if err != nil {
		return errors.New("the loader has no saved original for that stage")
	}
	dst := e.gameFile(filepath.Join("mapArt", mapName))
	for _, de := range des {
		if b, err := os.ReadFile(filepath.Join(back, de.Name())); err == nil {
			if err := writeFile(filepath.Join(dst, de.Name()), b); err != nil {
				return errors.New("Brawlhalla's folder is read-only. Run the loader as administrator")
			}
		}
	}
	delete(e.st.Stages2, mapName)
	return e.save()
}

// ImportMapPack unzips a pack of map art into the library under its own name.
func (e *Engine) ImportMapPack(zr *zip.Reader, name string) (*MapPack, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	name = clip(name, 60)
	if name == "" {
		name = "Map pack"
	}
	id := slug(name)
	if id == "" || id == "originals" {
		id = "pack"
	}
	for n := id; ; n = id + "-" + sum([]byte(n))[:4] {
		if _, err := os.Stat(e.packDir(n)); err != nil {
			id = n
			break
		}
	}
	dir := e.packDir(id)
	var total int64
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		if !strings.HasSuffix(lower, ".png") && !strings.HasSuffix(lower, ".jpg") {
			continue
		}
		// keep only "<map>/<file>" — drop any leading folder the zip wraps it in
		parts := strings.FieldsFunc(f.Name, func(r rune) bool { return r == '/' || r == '\\' })
		if len(parts) < 2 {
			continue
		}
		pdir, pfile := parts[len(parts)-2], parts[len(parts)-1]
		if pdir == "." || pdir == ".." || pfile == "." || pfile == ".." || len(pdir) > 80 || len(pfile) > 80 {
			continue
		}
		rel := filepath.Join(pdir, pfile)
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxFile))
		rc.Close()
		if err != nil {
			continue
		}
		total += int64(len(b))
		if total > maxTotal {
			os.RemoveAll(dir)
			return nil, errors.New("that map pack is too big")
		}
		writeFile(filepath.Join(dir, rel), b)
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, errors.New("that zip had no map art in it")
	}
	pk := MapPack{ID: id, Name: name}
	e.st.MapPacks = append(e.st.MapPacks, pk)
	return &pk, e.save()
}
