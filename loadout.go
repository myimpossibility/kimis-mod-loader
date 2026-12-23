package main

// Which mods are chosen, and how much of each: parts of a mod can be left out,
// so one mod's dashes can go with another one's weapons. A loadout is one such
// choice, kept under a name.

import (
	"errors"
	"sort"
	"strings"
)

// Look is a choice of mods: in order, their colors, and the parts left out.
type Look struct {
	Order  []string            `json:"order"`
	Colors map[string]string   `json:"colors,omitempty"`
	Off    map[string][]string `json:"off,omitempty"`
}
type Loadout struct {
	Name string `json:"name"`
	Look
	Names map[string]string `json:"names,omitempty"` // what the mods were called, in case one is deleted
}

const maxLoadouts = 60

// uses says whether a mod's file at p is wanted, given what is left out.
func uses(off map[string][]string, id, p string) bool {
	return len(off[id]) == 0 || !has(off[id], partOf(p))
}

func drop(l []string, s string) []string {
	o := []string{}
	for _, x := range l {
		if x != s {
			o = append(o, x)
		}
	}
	return o
}

func (e *Engine) setOff(id string, off []string) {
	if len(off) == 0 {
		delete(e.st.Off, id)
		return
	}
	if e.st.Off == nil {
		e.st.Off = map[string][]string{}
	}
	sort.Strings(off)
	e.st.Off[id] = off
}

// partOut leaves one part of a chosen mod out. A mod with nothing left is
// simply switched off.
func (e *Engine) partOut(m *Mod, part string) {
	off := append(drop(e.st.Off[m.ID], part), part)
	for _, p := range m.parts() {
		if !has(off, p) {
			e.setOff(m.ID, off)
			return
		}
	}
	e.st.Order = e.without(m.ID)
	e.setOff(m.ID, nil)
}

// SetPart switches one part of a mod. With swap, whatever it would cover or be
// covered by in other mods is switched off, which is what picking one means.
func (e *Engine) SetPart(id, part string, on, swap bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.mods[id]
	if m == nil {
		return errors.New("that mod is not in your library")
	}
	if !has(m.parts(), part) {
		return errors.New("that mod has no such part")
	}
	if !on {
		if has(e.st.Order, id) {
			e.partOut(m, part)
		}
		return e.save()
	}
	if !has(e.st.Order, id) {
		e.st.Order = append(e.st.Order, id)
		e.setOff(id, drop(m.parts(), part))
	} else {
		e.setOff(id, drop(e.st.Off[id], part))
	}
	if swap {
		for _, x := range e.meets(e.st.Order, e.st.Off) {
			if x.Count == 0 || partOf(x.Path) != part || (x.A != id && x.B != id) {
				continue
			}
			o := x.A
			if o == id {
				o = x.B
			}
			if has(e.st.Order, o) {
				e.partOut(e.mods[o], part)
			}
		}
	}
	return e.save()
}

// look is what is chosen now.
func (e *Engine) look() Look {
	l := Look{Order: append([]string{}, e.st.Order...), Colors: map[string]string{}, Off: map[string][]string{}}
	for _, id := range l.Order {
		if m := e.mods[id]; m != nil && m.Color != "" {
			l.Colors[id] = m.Color
		}
		if o := e.st.Off[id]; len(o) > 0 {
			l.Off[id] = append([]string{}, o...)
		}
	}
	return l
}

// same says whether two choices put the same things in the game.
func (e *Engine) same(a, b Look) bool {
	known := func(l Look) []string {
		o := []string{}
		for _, id := range l.Order {
			if e.mods[id] != nil {
				o = append(o, id)
			}
		}
		return o
	}
	x, y := known(a), known(b)
	if len(x) != len(y) {
		return false
	}
	at := map[string]int{}
	for i, id := range y {
		at[id] = i + 1
	}
	for _, id := range x {
		if at[id] == 0 || a.Colors[id] != b.Colors[id] || strings.Join(a.Off[id], "|") != strings.Join(b.Off[id], "|") {
			return false
		}
	}
	// the order only matters where two mods want the same thing
	for _, m := range e.meets(x, a.Off) {
		if m.Count > 0 && at[m.A] > at[m.B] {
			return false
		}
	}
	return true
}

func (e *Engine) findLoadout(name string) int {
	for i, l := range e.st.Loadouts {
		if strings.EqualFold(l.Name, name) {
			return i
		}
	}
	return -1
}

var errNoLoadout = errors.New("that loadout is gone")

// SaveLoadout keeps the present choice under a name. was is the loadout being
// renamed or replaced; empty makes a new one. With keep, only the name changes.
func (e *Engine) SaveLoadout(name, was string, keep bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if name = clip(name, 40); name == "" {
		return errors.New("give it a name")
	}
	at := -1
	if was != "" {
		if at = e.findLoadout(was); at < 0 {
			return errNoLoadout
		}
	}
	if i := e.findLoadout(name); i >= 0 && i != at {
		return errors.New("another loadout already has that name")
	}
	if keep {
		if at < 0 {
			return errNoLoadout
		}
		e.st.Loadouts[at].Name = name
		return e.save()
	}
	if len(e.st.Order) == 0 {
		return errors.New("switch on the mods you want in it first")
	}
	l := Loadout{Name: name, Look: e.look(), Names: map[string]string{}}
	for _, id := range l.Order {
		if m := e.mods[id]; m != nil {
			l.Names[id] = m.Name
		}
	}
	if at >= 0 {
		e.st.Loadouts[at] = l
	} else if len(e.st.Loadouts) >= maxLoadouts {
		return errors.New("that is as many loadouts as the loader keeps")
	} else {
		e.st.Loadouts = append(e.st.Loadouts, l)
	}
	return e.save()
}

func (e *Engine) DeleteLoadout(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.findLoadout(name)
	if i < 0 {
		return errNoLoadout
	}
	e.st.Loadouts = append(e.st.Loadouts[:i:i], e.st.Loadouts[i+1:]...)
	return e.save()
}

// UseLoadout chooses what a loadout holds; an empty name chooses nothing at
// all. It gives back the names of mods that are no longer in the library.
func (e *Engine) UseLoadout(name string) ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	gone := []string{}
	l := Loadout{}
	if name != "" {
		i := e.findLoadout(name)
		if i < 0 {
			return nil, errNoLoadout
		}
		l = e.st.Loadouts[i]
	}
	order, off := []string{}, map[string][]string{}
	for _, id := range l.Order {
		m := e.mods[id]
		if m == nil {
			gone = append(gone, l.Names[id])
			continue
		}
		order = append(order, id)
		if o := l.Off[id]; len(o) > 0 {
			off[id] = append([]string{}, o...)
		}
		if c := l.Colors[id]; c != "" && m.hasColor(c) {
			if e.st.Colors == nil {
				e.st.Colors = map[string]string{}
			}
			e.st.Colors[id] = c
		}
	}
	e.st.Order, e.st.Off = order, off
	if err := e.save(); err != nil {
		return nil, err
	}
	return gone, e.loadMods()
}

func (m *Mod) hasColor(name string) bool {
	for _, c := range m.Colors {
		if c.Name == name {
			return true
		}
	}
	return false
}

// renamed carries a mod's new id through everything that remembers it.
func (st *State) renamed(id, to string) {
	list := func(l []string) {
		for i := range l {
			if l[i] == id {
				l[i] = to
			}
		}
	}
	name := func(m map[string]string) {
		if c, ok := m[id]; ok {
			m[to] = c
			delete(m, id)
		}
	}
	off := func(m map[string][]string) {
		if c, ok := m[id]; ok {
			m[to] = c
			delete(m, id)
		}
	}
	list(st.Order)
	list(st.Applied)
	name(st.Colors)
	name(st.Wore)
	off(st.Off)
	off(st.WoreOff)
	for i := range st.Loadouts {
		l := &st.Loadouts[i]
		list(l.Order)
		name(l.Colors)
		name(l.Names)
		off(l.Off)
	}
}
