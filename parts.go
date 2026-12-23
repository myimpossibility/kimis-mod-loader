package main

// What each game file is, in words a player would use. The one table both the
// window and the catalogue go by.

import (
	"path"
	"strings"
)

var partOrder = []string{"Dashes", "Dodges & chasedodges", "Hit animations", "KO effects", "Weapons", "Signatures", "Skins", "Maps", "Menus", "Other"}

var weaponNames = map[string]bool{"axe": true, "boots": true, "bow": true, "cannon": true, "chakram": true, "fists": true, "greatsword": true, "hammer": true,
	"katar": true, "lance": true, "orb": true, "pistols": true, "scythe": true, "spear": true, "sword": true, "unarmed": true}

func partOf(p string) string {
	l := strings.ToLower(p)
	b := strings.TrimSuffix(path.Base(l), path.Ext(l))
	after := func(pre string) (string, bool) { return strings.CutPrefix(b, pre) }
	switch {
	case strings.HasPrefix(l, "mapart/"), l == strings.ToLower(dynamic), strings.Contains(b, "mapartanims"), b == "sfx_level":
		return "Maps"
	case strings.HasPrefix(l, "images/"), strings.HasPrefix(b, "ui_"):
		return "Menus"
	case b == "sfx_1":
		return "Dashes"
	case b == "bones_ahsoka": // the game keeps every legend's dodges in here
		return "Dodges & chasedodges"
	case b == "sfx_hitreacts":
		return "Hit animations"
	case strings.HasPrefix(b, "sfx_ko"), b == "bones_ko":
		return "KO effects"
	case strings.HasPrefix(b, "gfx_weapons"):
		return "Weapons"
	}
	if s, ok := after("bones_"); ok {
		if weaponNames[s] {
			return "Weapons"
		}
		return "Skins"
	}
	if _, ok := after("sfx_"); ok {
		return "Signatures"
	}
	if _, ok := after("gfx_"); ok {
		return "Skins"
	}
	return "Other"
}

// parts lists the kinds of thing a mod changes, in a fixed order.
func (m *Mod) parts() []string {
	has := map[string]bool{}
	for _, p := range m.Patches {
		has[partOf(p.Path)] = true
	}
	for _, p := range m.Files {
		has[partOf(p)] = true
	}
	if len(m.Stages) > 0 {
		has["Maps"] = true
	}
	out := []string{}
	for _, p := range partOrder {
		if has[p] {
			out = append(out, p)
		}
	}
	return out
}
