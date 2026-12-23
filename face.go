package main

// Faces: the pictures a mod is shown by. The window draws them, because it can
// play the game's art; this side hands it the art and keeps what it drew.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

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

// UseFace puts one of a mod's faces first, in place of any picture it had.
func (e *Engine) UseFace(id string, i int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil || i < 0 || i >= len(m.Faces) {
		return errors.New("that face is gone")
	}
	f := m.Faces[i]
	m.setFaces(append([]Face{f}, append(append([]Face{}, m.Faces[:i]...), m.Faces[i+1:]...)...))
	if m.Preview != "" {
		os.Remove(filepath.Join(m.dir, m.Preview))
		m.Preview = ""
	}
	return m.saveMeta()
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
