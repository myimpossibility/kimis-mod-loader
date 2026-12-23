package main

// Reading and combining Brawlhalla .swf art.
//
// KIS changes a .swf in exactly one way: it replaces shape tags, and adds the
// bitmaps those new shapes point at. Everything else (sprites, names, code) is
// left byte for byte alone. So a mod is fully described by "these shapes became
// these", and two mods can share a file as long as they changed different shapes.
//
// Working this way also means a mod can never carry code into the game: only
// shape and bitmap tags are ever taken from one.

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

type tag struct {
	code int
	raw  []byte // header and body
	body []byte
}

type swf struct {
	sig   [4]byte
	head  []byte // rect, frame rate, frame count
	tags  []tag
	maxID int
}

type hash16 [16]byte

const maxSwfBody = 400 << 20

var defineCodes = map[int]bool{2: true, 6: true, 7: true, 10: true, 11: true, 13: true, 14: true, 20: true, 21: true, 22: true, 32: true, 33: true, 34: true, 35: true, 36: true, 37: true, 39: true, 46: true, 48: true, 60: true, 75: true, 83: true, 84: true, 87: true, 90: true, 91: true}
var shapeVer = map[int]int{2: 1, 22: 2, 32: 3, 83: 4}
var bitmapCodes = map[int]bool{6: true, 20: true, 21: true, 35: true, 36: true, 90: true}

func (t tag) id() int { return int(binary.LittleEndian.Uint16(t.body)) }

func parseSwf(b []byte) (*swf, error) {
	if len(b) < 12 {
		return nil, errors.New("not a .swf file")
	}
	var body []byte
	switch string(b[:3]) {
	case "FWS":
		body = b[8:]
	case "CWS":
		zr, err := zlib.NewReader(bytes.NewReader(b[8:]))
		if err != nil {
			return nil, fmt.Errorf("damaged .swf: %w", err)
		}
		body, err = io.ReadAll(io.LimitReader(zr, maxSwfBody))
		if err != nil {
			return nil, fmt.Errorf("damaged .swf: %w", err)
		}
	default:
		return nil, errors.New("not a .swf file this can read")
	}
	if len(body) < 8 {
		return nil, errors.New("damaged .swf")
	}
	s := &swf{}
	copy(s.sig[:], b[:4])
	h := (5+int(body[0]>>3)*4+7)/8 + 4
	if h > len(body) {
		return nil, errors.New("damaged .swf header")
	}
	s.head = body[:h]
	p := h
	for p+2 <= len(body) {
		v := int(binary.LittleEndian.Uint16(body[p:]))
		code, ln, start := v>>6, v&63, p
		p += 2
		if ln == 63 {
			if p+4 > len(body) {
				return nil, errors.New("damaged .swf: cut short")
			}
			ln = int(binary.LittleEndian.Uint32(body[p:]))
			p += 4
		}
		if ln < 0 || p+ln > len(body) {
			return nil, errors.New("damaged .swf: cut short")
		}
		t := tag{code, body[start : p+ln], body[p : p+ln]}
		if defineCodes[code] {
			if ln < 2 {
				return nil, errors.New("damaged .swf: empty character")
			}
			if t.id() > s.maxID {
				s.maxID = t.id()
			}
		}
		s.tags = append(s.tags, t)
		p += ln
		if code == 0 {
			break
		}
	}
	if len(s.tags) == 0 || s.tags[len(s.tags)-1].code != 0 {
		return nil, errors.New("damaged .swf: no end")
	}
	return s, nil
}

func longTag(code int, body []byte) []byte {
	out := make([]byte, 6, 6+len(body))
	binary.LittleEndian.PutUint16(out, uint16(code<<6|63))
	binary.LittleEndian.PutUint32(out[2:], uint32(len(body)))
	return append(out, body...)
}

func tagHash(t tag) hash16 {
	h := sha256.New()
	h.Write([]byte{byte(t.code)})
	h.Write(t.body[2:])
	var o hash16
	copy(o[:], h.Sum(nil))
	return o
}

// ---- the start of a shape, far enough to find which bitmaps it uses ----

type bitReader struct {
	b    []byte
	p, n int
	bad  bool
}

func (r *bitReader) ub(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		if r.p >= len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | int(r.b[r.p]>>(7-r.n)&1)
		if r.n++; r.n == 8 {
			r.n = 0
			r.p++
		}
	}
	return v
}
func (r *bitReader) align() {
	if r.n > 0 {
		r.n = 0
		r.p++
	}
}
func (r *bitReader) skip(n int) {
	r.align()
	if r.p += n; r.p > len(r.b) {
		r.bad = true
	}
}
func (r *bitReader) u8() int { r.align(); return r.ub(8) }
func (r *bitReader) rect() {
	r.align()
	n := r.ub(5)
	r.ub(n)
	r.ub(n)
	r.ub(n)
	r.ub(n)
	r.align()
}
func (r *bitReader) matrix() {
	r.align()
	for i := 0; i < 2; i++ {
		if r.ub(1) == 1 {
			n := r.ub(5)
			r.ub(n)
			r.ub(n)
		}
	}
	n := r.ub(5)
	r.ub(n)
	r.ub(n)
	r.align()
}

// bitmapRefs gives the offsets, inside a shape's body, of the bitmap ids its
// fill styles name.
func bitmapRefs(code int, body []byte) ([]int, bool) {
	ver := shapeVer[code]
	if ver == 0 {
		return nil, true
	}
	r := &bitReader{b: body, p: 2}
	r.rect()
	if ver == 4 {
		r.rect()
		r.skip(1)
	}
	n := r.u8()
	if n == 255 && ver >= 2 {
		n = r.u8() | r.u8()<<8
	}
	col := 3
	if ver >= 3 {
		col = 4
	}
	var out []int
	for i := 0; i < n && !r.bad; i++ {
		switch t := r.u8(); {
		case t == 0:
			r.skip(col)
		case t == 0x10 || t == 0x12 || t == 0x13:
			r.matrix()
			g := r.u8() & 15
			r.skip(g * (1 + col))
			if t == 0x13 {
				r.skip(2)
			}
		case t >= 0x40 && t <= 0x43:
			r.align()
			out = append(out, r.p)
			r.skip(2)
			r.matrix()
		default:
			return nil, false
		}
	}
	return out, !r.bad
}

// ---- a mod's changes to one .swf ----

type bmp struct {
	id   int
	code int
	body []byte
}
type change struct {
	id   int    // which character
	base hash16 // what it looked like before, so a game update can be noticed
	code int
	body []byte
	uses []bmp
}
type patch struct{ changes []change }

var errOtherVersion = errors.New("made for a different version of Brawlhalla")

// diffSwf works out what a modded file changed.
func diffSwf(base, mod *swf) (*patch, error) {
	bi, mi := map[int]tag{}, map[int]tag{}
	// pictures another mod has added to the player's file are not the game's
	extra := map[int]bool{}
	if looksModded(base) {
		top := base.topShape()
		for _, t := range base.tags {
			if bitmapCodes[t.code] && t.id() > top {
				extra[t.id()] = true
			}
		}
	}
	for _, t := range base.tags {
		if defineCodes[t.code] && !extra[t.id()] {
			bi[t.id()] = t
		}
	}
	for _, t := range mod.tags {
		if defineCodes[t.code] {
			mi[t.id()] = t
		}
	}
	for id, t := range bi {
		if _, ok := mi[id]; !ok && !bitmapCodes[t.code] {
			return nil, errOtherVersion
		}
	}
	added := map[int]tag{}
	for id, t := range mi {
		if _, ok := bi[id]; !ok {
			if !bitmapCodes[t.code] {
				return nil, errOtherVersion
			}
			added[id] = t
		}
	}
	p, used := &patch{}, map[int]bool{}
	for id, m := range mi {
		b, ok := bi[id]
		if !ok || (b.code == m.code && bytes.Equal(b.body, m.body)) {
			continue
		}
		isShape := shapeVer[b.code] > 0 && shapeVer[m.code] > 0
		if !isShape && !(bitmapCodes[b.code] && bitmapCodes[m.code]) {
			return nil, errOtherVersion
		}
		c := change{id: id, base: tagHash(b), code: m.code, body: m.body}
		refs, ok := bitmapRefs(m.code, m.body)
		if !ok && len(added) > 0 {
			return nil, fmt.Errorf("shape %d is not something KIS writes", id)
		}
		seen := map[int]bool{}
		for _, o := range refs {
			bid := int(binary.LittleEndian.Uint16(m.body[o:]))
			if t, ok := added[bid]; ok && !seen[bid] {
				seen[bid], used[bid] = true, true
				c.uses = append(c.uses, bmp{bid, t.code, t.body})
			}
		}
		p.changes = append(p.changes, c)
	}
	if len(p.changes) == 0 {
		if looksModded(base) {
			return nil, errors.New("this mod is already in your game, put there by hand. Verify integrity in Steam to clear it, then add it here")
		}
		return nil, errors.New("identical to the game's own file")
	}
	sort.Slice(p.changes, func(i, j int) bool { return p.changes[i].id < p.changes[j].id })
	return p, nil
}

// topShape is the highest id that is not a picture's. KIS numbers the pictures
// it adds from above there.
func (s *swf) topShape() int {
	top := 0
	for _, t := range s.tags {
		if defineCodes[t.code] && !bitmapCodes[t.code] && t.id() > top {
			top = t.id()
		}
	}
	return top
}

// looksModded spots a file KIS has already written to: a bitmap straight
// before a one-fill shape that shows it, with an id above every shape's.
func looksModded(s *swf) bool {
	top := s.topShape()
	for i, t := range s.tags[:len(s.tags)-1] {
		if t.code != 36 || t.id() <= top {
			continue
		}
		n := s.tags[i+1]
		if n.code != 32 {
			continue
		}
		if r, ok := bitmapRefs(32, n.body); ok && len(r) == 1 && int(binary.LittleEndian.Uint16(n.body[r[0]:])) == t.id() {
			return true
		}
	}
	return false
}

// bounds is the box a shape is drawn in.
func (t tag) bounds() (x0, x1, y0, y1 float64) {
	r := &bitReader{b: t.body, p: 2}
	n := r.ub(5)
	s := func() float64 {
		v := r.ub(n)
		if n > 0 && v >= 1<<(n-1) {
			v -= 1 << n
		}
		return float64(v)
	}
	return s(), s(), s(), s()
}

// alike says whether two shapes sit in much the same place at much the same
// size. A mod changes how a shape looks and leaves it where it was, so this
// tells a shape someone else has modded from an unrelated one.
func alike(a, b tag) bool {
	ax0, ax1, ay0, ay1 := a.bounds()
	bx0, bx1, by0, by1 := b.bounds()
	area := func(x0, x1, y0, y1 float64) float64 { return max(0, x1-x0) * max(0, y1-y0) }
	in := area(max(ax0, bx0), min(ax1, bx1), max(ay0, by0), min(ay1, by1))
	all := area(ax0, ax1, ay0, ay1) + area(bx0, bx1, by0, by1) - in
	return all <= 0 || in/all > .35
}

// retarget points a patch at the file as it is now. A shape that is unchanged
// is found by its contents, even if an update renumbered it. One that another
// mod or an update has redrawn is replaced, as long as it is still the same
// shape. Anything else is left alone and counted.
func (p *patch) retarget(base *swf) (map[int]change, int) {
	byID, byHash := map[int]tag{}, map[hash16][]int{}
	for _, t := range base.tags {
		if shapeVer[t.code] > 0 || bitmapCodes[t.code] {
			byID[t.id()] = t
			h := tagHash(t)
			byHash[h] = append(byHash[h], t.id())
		}
	}
	out := map[int]change{}
	var rest []change
	good := 0
	for _, c := range p.changes {
		t, ok := byID[c.id]
		if ok && tagHash(t) == c.base {
			out[c.id] = c
			good++
		} else if ids := byHash[c.base]; len(ids) == 1 {
			out[ids[0]] = c
			good++
		} else {
			rest = append(rest, c)
		}
	}
	var odd []change
	for _, c := range rest {
		t, ok := byID[c.id]
		if _, taken := out[c.id]; !ok || taken || (shapeVer[t.code] > 0) != (shapeVer[c.code] > 0) {
			continue
		}
		if shapeVer[c.code] == 0 || alike(t, tag{code: c.code, body: c.body}) {
			out[c.id] = c
			good++
		} else {
			odd = append(odd, c)
		}
	}
	// In a file someone has modded, if nearly everything else lines up, the odd
	// ones out are shapes that mod resized. In a clean one they are the game's
	// own redrawing, and stay.
	if len(odd) > 0 && good*10 >= len(p.changes)*8 && looksModded(base) {
		for _, c := range odd {
			out[c.id] = c
		}
	}
	return out, len(p.changes) - len(out)
}

// buildSwf writes the base file with the given changes in it.
func buildSwf(base *swf, ch map[int]change) ([]byte, error) {
	var body bytes.Buffer
	body.Write(base.head)
	next := base.maxID + 1
	for _, t := range base.tags {
		if shapeVer[t.code] == 0 && !bitmapCodes[t.code] {
			body.Write(t.raw)
			continue
		}
		c, ok := ch[t.id()]
		if !ok {
			body.Write(t.raw)
			continue
		}
		nb := append([]byte(nil), c.body...)
		binary.LittleEndian.PutUint16(nb, uint16(t.id()))
		renum := map[int]int{}
		for _, b := range c.uses {
			if next > 65534 {
				return nil, errors.New("too many images for one file; switch off a mod that uses it")
			}
			bb := append([]byte(nil), b.body...)
			binary.LittleEndian.PutUint16(bb, uint16(next))
			body.Write(longTag(b.code, bb))
			renum[b.id] = next
			next++
		}
		if len(renum) > 0 {
			refs, _ := bitmapRefs(c.code, nb)
			for _, o := range refs {
				if n, ok := renum[int(binary.LittleEndian.Uint16(nb[o:]))]; ok {
					binary.LittleEndian.PutUint16(nb[o:], uint16(n))
				}
			}
		}
		body.Write(longTag(c.code, nb))
	}
	var out bytes.Buffer
	out.Write([]byte{'C', 'W', 'S', base.sig[3], 0, 0, 0, 0})
	zw := zlib.NewWriter(&out)
	zw.Write(body.Bytes())
	zw.Close()
	b := out.Bytes()
	binary.LittleEndian.PutUint32(b[4:], uint32(body.Len()+8))
	return b, nil
}

// ---- patch files ----

func (p *patch) encode() []byte {
	var o bytes.Buffer
	o.WriteString("KMP1")
	w := func(v any) { binary.Write(&o, binary.LittleEndian, v) }
	blob := func(b []byte) { w(uint32(len(b))); o.Write(b) }
	w(uint32(len(p.changes)))
	for _, c := range p.changes {
		w(uint16(c.id))
		o.Write(c.base[:])
		w(uint8(c.code))
		blob(c.body)
		w(uint16(len(c.uses)))
		for _, b := range c.uses {
			w(uint16(b.id))
			w(uint8(b.code))
			blob(b.body)
		}
	}
	return o.Bytes()
}

func decodePatch(b []byte) (*patch, error) {
	bad := errors.New("damaged mod file")
	if len(b) < 8 || string(b[:4]) != "KMP1" {
		return nil, bad
	}
	r, fail := b[4:], false
	take := func(n int) []byte {
		if n < 0 || n > len(r) {
			fail = true
			return make([]byte, 4)
		}
		v := r[:n]
		r = r[n:]
		return v
	}
	u16 := func() int { return int(binary.LittleEndian.Uint16(take(2))) }
	u32 := func() int { return int(binary.LittleEndian.Uint32(take(4))) }
	p := &patch{}
	for n := u32(); n > 0 && !fail; n-- {
		c := change{id: u16()}
		copy(c.base[:], take(16))
		c.code = int(take(1)[0])
		c.body = take(u32())
		// only art may come out of a mod, whatever the file claims to hold
		if len(c.body) < 2 || (shapeVer[c.code] == 0 && !bitmapCodes[c.code]) {
			return nil, bad
		}
		for k := u16(); k > 0 && !fail; k-- {
			x := bmp{id: u16(), code: int(take(1)[0])}
			x.body = take(u32())
			if len(x.body) < 2 || !bitmapCodes[x.code] {
				return nil, bad
			}
			c.uses = append(c.uses, x)
		}
		p.changes = append(p.changes, c)
	}
	if fail || len(p.changes) == 0 {
		return nil, bad
	}
	return p, nil
}
