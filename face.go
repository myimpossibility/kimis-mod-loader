package main

// Faces: the pictures a mod is shown by. The window draws them, because it can
// play the game's art; this side hands it the art and keeps what it drew.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// faceSet goes up when faces are chosen in a new way. Set 2: mods of the same
// kind are all shown by the same animation, so they can be told apart at a glance.
// Set 3: a full set's faces say which part each one shows.
const faceSet = 3

var shownBy = map[string]string{"Dashes": "Wall Slip Jump Dust", "Dodges & chasedodges": "Dodge", "Hit effects": "Hit: Explosion"}

var ownFace = regexp.MustCompile(`^faces/\d\.webp$`)

// freshen asks for new faces where the old way of choosing gave a mod a
// different one from the rest of its kind. A face someone picked is kept.
func (m *Mod) freshen() {
	p := m.about()
	if m.Preview != "" || (len(p) == 1 && shownBy[p[0]] == "") {
		return
	}
	old := func(set int, f []Face) bool {
		if len(p) > 1 {
			return set < faceSet && len(f) > 0 && f[0].Part == "" && ownFace.MatchString(f[0].File)
		}
		return set < 2 && len(f) > 0 && f[0].Name != shownBy[p[0]] && ownFace.MatchString(f[0].File)
	}
	if len(m.Colors) == 0 && old(m.FaceSet, m.Faces) {
		m.Faced = false
	}
	for i := range m.Colors {
		if c := &m.Colors[i]; old(c.FaceSet, c.Faces) {
			c.Faced = false
		}
	}
}

// Art gives one game file as it looks with only this mod in it, and which
// shapes the mod changed.
func (e *Engine) Art(id, color, p string) ([]byte, []int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return nil, nil, errors.New("that mod is not in your library")
	}
	m = m.in(color)
	for _, x := range m.Patches {
		if x.Path != p {
			continue
		}
		van, ok, err := e.vanilla(e.locate(p))
		if err != nil || !ok {
			return nil, nil, errors.New("the game does not have that file")
		}
		s, err := parseSwf(van)
		if err != nil {
			return nil, nil, err
		}
		q, err := m.patch(p)
		if err != nil {
			return nil, nil, err
		}
		ch, _ := q.retarget(s)
		ids := []int{}
		for i := range ch {
			ids = append(ids, i)
		}
		sort.Ints(ids)
		b, err := buildSwf(s, ch)
		return b, ids, err
	}
	return nil, nil, errors.New("that mod does not change that file")
}

func (e *Engine) SetFaces(id, color, hex string, faces []Face, pics [][]byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return errors.New("that mod is not in your library")
	}
	was := m.Color
	m.wear(color)
	defer func() { m.wear(was) }()
	if len(faces) != len(pics) || len(faces) > maxFaces {
		return errors.New("those pictures do not add up")
	}
	for i := range faces {
		if !faces[i].ok() || !isWebp(pics[i]) {
			return errors.New("that is not a picture")
		}
	}
	os.RemoveAll(m.at("faces"))
	for i := range faces {
		faces[i].File, faces[i].Name = fmt.Sprintf("faces/%d.webp", i), clip(faces[i].Name, 48)
		if err := writeFile(m.at(faces[i].File), pics[i]); err != nil {
			return err
		}
	}
	m.setFaces(faces)
	for i := range m.Colors {
		if m.Colors[i].Name == m.Color && m.Colors[i].Hex == "" {
			m.Colors[i].Hex = cleanHex(hex)
		}
	}
	return m.saveMeta()
}

// AddFace puts a new face first, in place of any picture the mod had.
func (e *Engine) AddFace(id, color string, f Face, pic []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return errors.New("that mod is not in your library")
	}
	if !f.ok() || !isWebp(pic) {
		return errors.New("that is not a picture")
	}
	was := m.Color
	m.wear(color)
	defer func() { m.wear(was) }()
	f.File, f.Name = "faces/"+sum(pic)[:12]+".webp", clip(f.Name, 48)
	if err := writeFile(m.at(f.File), pic); err != nil {
		return err
	}
	list := []Face{f}
	for _, x := range m.Faces {
		if x.File == f.File {
			continue
		}
		if x.Name != f.Name && len(list) < maxFaces {
			list = append(list, x)
		} else {
			os.Remove(m.at(x.File))
		}
	}
	m.setFaces(list)
	if m.Preview != "" {
		os.Remove(filepath.Join(m.dir, m.Preview))
		m.Preview = ""
	}
	return m.saveMeta()
}

// Original gives a game file as it was before the loader changed it.
func (e *Engine) Original(p string) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := safeRel(p); err != nil {
		return nil, err
	}
	if e.st.Game == "" {
		return nil, errors.New("Brawlhalla was not found")
	}
	b, ok, err := e.vanilla(e.locate(p))
	if err == nil && !ok {
		err = errors.New("the game does not have that file")
	}
	return b, err
}

func (m *Mod) saveMeta() error {
	j, _ := json.MarshalIndent(m.record(), "", " ")
	return writeFile(filepath.Join(m.dir, "mod.json"), j)
}

func (m *Mod) hasFile(p string) bool {
	for _, f := range m.Files {
		if f == p {
			return true
		}
	}
	for _, f := range m.Faces {
		if strings.EqualFold(f.File, p) {
			return true
		}
	}
	return false
}
