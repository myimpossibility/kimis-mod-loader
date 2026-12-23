package main

// Stage data. Dynamic.swz holds every stage in the game, so two map mods that
// each ship a whole copy cannot both be installed. Swapping single stages into
// the player's own archive lets them, and keeps working after a game update.
//
// The archive's key changes with updates, so it is found again each time among
// the integers in the player's own BrawlhallaAir.swf, the way KIS does it.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"regexp"
	"sort"
	"strings"
)

type well struct {
	s [16]uint32
	i int
}

func newWell(seed uint32) *well {
	w := &well{}
	w.s[0] = seed
	for i := 1; i < 16; i++ {
		p := w.s[i-1]
		w.s[i] = 1812433253*(p^p>>30) + uint32(i)
	}
	return w
}

func (w *well) next() uint32 {
	a, c := w.s[w.i], w.s[(w.i+13)&15]
	b := a ^ c ^ a<<16 ^ c<<15
	c = w.s[(w.i+9)&15]
	c ^= c >> 11
	a = b ^ c
	w.s[w.i] = a
	d := a ^ a<<5&0xDA442D24
	w.i = (w.i + 15) & 15
	a = w.s[w.i]
	w.s[w.i] = a ^ b ^ d ^ a<<2 ^ b<<18 ^ c<<28
	return w.s[w.i]
}

func swzStart(seed, key uint32) (*well, uint32) {
	r, h := newWell(seed^key), uint32(0x2DF4A1CD)
	for n := key%0x1F + 5; n > 0; n-- {
		h ^= r.next()
	}
	return r, h
}

func swzKeyOK(b []byte, key uint32) bool {
	_, h := swzStart(binary.BigEndian.Uint32(b[4:]), key)
	return h == binary.BigEndian.Uint32(b)
}

func readSwz(b []byte, key uint32) ([][]byte, error) {
	if len(b) < 8 || !swzKeyOK(b, key) {
		return nil, errors.New("the stage archive could not be unlocked")
	}
	r, _ := swzStart(binary.BigEndian.Uint32(b[4:]), key)
	var out [][]byte
	p := 8
	for p+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[p:]) ^ r.next())
		r.next()
		sum := binary.BigEndian.Uint32(b[p+8:])
		p += 12
		if n < 0 || n > len(b)-p {
			return nil, errors.New("the stage archive is damaged")
		}
		buf := append([]byte(nil), b[p:p+n]...)
		p += n
		h := r.next()
		for i := range buf {
			sh := uint(i & 15)
			buf[i] ^= byte(uint32(0xFF) << sh & r.next() >> sh)
			h = uint32(buf[i]) ^ bits.RotateLeft32(h, -(i%7+1))
		}
		if h != sum {
			return nil, errors.New("the stage archive is damaged")
		}
		zr, err := zlib.NewReader(bytes.NewReader(buf))
		if err != nil {
			return nil, err
		}
		e, err := io.ReadAll(io.LimitReader(zr, 64<<20))
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func writeSwz(entries [][]byte, key uint32) []byte {
	const seed = 0x4B495321
	r, h := swzStart(seed, key)
	out := binary.BigEndian.AppendUint32(nil, h)
	out = binary.BigEndian.AppendUint32(out, seed)
	for _, e := range entries {
		var z bytes.Buffer
		zw, _ := zlib.NewWriterLevel(&z, 9)
		zw.Write(e)
		zw.Close()
		c := z.Bytes()
		out = binary.BigEndian.AppendUint32(out, uint32(len(c))^r.next())
		out = binary.BigEndian.AppendUint32(out, uint32(len(e))^r.next())
		h := r.next()
		enc := make([]byte, len(c))
		for i, x := range c {
			sh := uint(i & 15)
			enc[i] = x ^ byte(uint32(0xFF)<<sh&r.next()>>sh)
			h = uint32(x) ^ bits.RotateLeft32(h, -(i%7+1))
		}
		out = binary.BigEndian.AppendUint32(out, h)
		out = append(out, enc...)
	}
	return out
}

func findSwzKey(air, swz []byte) (uint32, error) {
	s, err := parseSwf(air)
	if err != nil {
		return 0, fmt.Errorf("BrawlhallaAir.swf: %w", err)
	}
	if len(swz) < 8 {
		return 0, errors.New("the stage archive is damaged")
	}
	for _, t := range s.tags {
		a := t.body
		if t.code == 82 && len(a) > 4 {
			z := bytes.IndexByte(a[4:], 0)
			if z < 0 {
				continue
			}
			a = a[4+z+1:]
		} else if t.code != 72 {
			continue
		}
		p := 4
		u30 := func() uint32 {
			var v uint32
			for s := uint(0); s < 35 && p < len(a); s += 7 {
				x := a[p]
				p++
				v |= uint32(x&0x7F) << s
				if x < 0x80 {
					break
				}
			}
			return v
		}
		for pool := 0; pool < 2; pool++ {
			for n := int(u30()) - 1; n > 0 && p < len(a); n-- {
				if k := u30(); swzKeyOK(swz, k) {
					return k, nil
				}
			}
		}
	}
	return 0, errors.New("this version of Brawlhalla locks its stages in a new way, so stage mods need a loader update")
}

var levelNameRe = regexp.MustCompile(`^\s*<LevelDesc\b[^>]*?\bLevelName="([^"]+)"`)

func levelName(e []byte) string {
	if m := levelNameRe.FindSubmatch(e); m != nil {
		return string(m[1])
	}
	return ""
}

// layoutOf lists what decides where a player can stand, spawn and be knocked
// out, so a stage that only looks different can be told from one that plays
// differently.
func layoutOf(e []byte) (string, bool) {
	d := xml.NewDecoder(bytes.NewReader(e))
	d.Strict = false
	var out []string
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}
		if s, ok := t.(xml.StartElement); ok {
			n := s.Name.Local
			if strings.Contains(n, "Collision") || strings.Contains(n, "Spawn") || strings.Contains(n, "spawn") || strings.HasSuffix(n, "Kill") || n == "MovingPlatform" {
				var a []string
				for _, x := range s.Attr {
					a = append(a, x.Name.Local+"="+x.Value)
				}
				sort.Strings(a)
				out = append(out, n+" "+strings.Join(a, " "))
			}
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n"), true
}
