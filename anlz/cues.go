package anlz

import (
	"cmp"
	"encoding/binary"
	"slices"
	"strings"
	"unicode/utf16"

	cdb "github.com/DEADBA5E/CDB/v2"
)

const (
	KindHot    = "hot_cue"
	KindMemory = "memory_cue"

	hotCueList = 1
	provider   = "rekordbox"
)

// ! eachTag visits the sections of an analysis file, and the entries of a section, which look the same. It stops at
// ! one that is damaged.
func eachTag(b []byte, visit func(name string, header int, tag []byte)) {
	for len(b) >= minTag {
		header, size := int(binary.BigEndian.Uint32(b[4:])), int(binary.BigEndian.Uint32(b[8:]))
		if header < minTag || size < header || size > len(b) {
			return
		}
		visit(string(b[:4]), header, b[:size])
		b = b[size:]
	}
}

// ! Cues reads the cues of a track from its analysis files, which is where rekordbox keeps them on a drive: its cue
// ! table is empty. The PCO2 sections have all of them, with colors and comments. Older files only have PCOB.
func Cues(files []cdb.AnalysisFile) []cdb.Cue {
	var full, plain []cdb.Cue
	for _, f := range files {
		if len(f.Data) < minTag || string(f.Data[:4]) != "PMAI" {
			continue
		}
		start := int64(binary.BigEndian.Uint32(f.Data[4:]))
		if start > int64(len(f.Data)) {
			continue
		}
		eachTag(f.Data[start:], func(name string, header int, tag []byte) {
			if name != "PCO2" && name != "PCOB" {
				return
			}
			eachTag(tag[header:], func(name string, _ int, entry []byte) {
				if c, ok := extendedCue(name, entry); ok {
					full = append(full, c)
				}
				if c, ok := plainCue(name, entry); ok {
					plain = append(plain, c)
				}
			})
		})
	}
	out := full
	if len(out) == 0 {
		out = plain
	}
	value := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	order := func(a, b cdb.Cue) int {
		return cmp.Or(cmp.Compare(*b.ListType, *a.ListType), cmp.Compare(value(a.HotCue), value(b.HotCue)), cmp.Compare(*a.TimeMs, *b.TimeMs), cmp.Compare(value(a.LoopTimeMs), value(b.LoopTimeMs)))
	}
	slices.SortStableFunc(out, order)
	out = slices.CompactFunc(out, func(a, b cdb.Cue) bool { return order(a, b) == 0 })
	for i := range out {
		out[i].CueIndex = int64(i)
	}
	return out
}

func extendedCue(name string, b []byte) (cdb.Cue, bool) {
	const colorID, comment, denominator, kind, loop, numerator, slot, text, time = 0x1c, 0x28, 0x26, 0x10, 0x18, 0x24, 0x0c, 0x2c, 0x14
	if name != "PCP2" || len(b) < colorID+1 {
		return cdb.Cue{}, false
	}
	c := newCue(binary.BigEndian.Uint32(b[slot:]), b[kind], binary.BigEndian.Uint32(b[time:]), binary.BigEndian.Uint32(b[loop:]))
	c.ColorID = nonzero(int64(b[colorID]))
	if len(b) < text {
		return c, true
	}
	c.LoopDenominator, c.LoopNumerator = nonzero(int64(binary.BigEndian.Uint16(b[denominator:]))), nonzero(int64(binary.BigEndian.Uint16(b[numerator:])))
	n := int64(binary.BigEndian.Uint32(b[comment:]))
	if n > int64(len(b)-text) {
		return c, true
	}
	u := make([]uint16, n/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[text+2*i:])
	}
	if s := strings.TrimRight(string(utf16.Decode(u)), "\x00"); s != "" {
		c.Comment = &s
	}
	if color := b[text+n:]; len(color) >= 4 && (color[0] != 0 || color[1] != 0 || color[2] != 0 || color[3] != 0) {
		c.ColorBlue, c.ColorCode, c.ColorGreen, c.ColorRed = new(int64(color[3])), new(int64(color[0])), new(int64(color[2])), new(int64(color[1]))
	}
	return c, true
}

func plainCue(name string, b []byte) (cdb.Cue, bool) {
	const kind, loop, size, slot, time = 0x1c, 0x24, 0x28, 0x0c, 0x20
	if name != "PCPT" || len(b) < size {
		return cdb.Cue{}, false
	}
	return newCue(binary.BigEndian.Uint32(b[slot:]), b[kind], binary.BigEndian.Uint32(b[time:]), binary.BigEndian.Uint32(b[loop:])), true
}

// ! newCue numbers hot cues as rekordbox does in its databases, and as the other tools for CDB do: A to C are 1 to 3, and
// ! D to H are 5 to 9. In analysis files they are 1 to 8.
func newCue(slot uint32, kind byte, time, loop uint32) cdb.Cue {
	c := cdb.Cue{Kind: new(KindMemory), ListType: new(int64(0)), Source: new(provider), TimeMs: new(int64(time))}
	if slot > 0 {
		c.HotCue, c.Kind, c.ListType = new(cdb.HotCueNumber(int64(slot))), new(KindHot), new(int64(hotCueList))
	}
	if kind == cueLoop && loop != NoLoop {
		c.LoopTimeMs = new(int64(loop))
	}
	return c
}

func nonzero(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

// ! FromCDB is a library's cue as an analysis file holds it.
func FromCDB(c cdb.Cue) Cue {
	number := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return max(*p, 0)
	}
	out := Cue{
		ColorID: byte(number(c.ColorID)), Denominator: uint16(number(c.LoopDenominator)), Hot: uint32(cdb.HotCueSlot(number(c.HotCue))),
		LoopMs: NoLoop, Numerator: uint16(number(c.LoopNumerator)), TimeMs: uint32(number(c.TimeMs)),
	}
	if out.Hot > 0 {
		code := c.HotCueColor()
		out.Color = Color{Blue: byte(number(c.ColorBlue)), Code: byte(code), Green: byte(number(c.ColorGreen)), Red: byte(number(c.ColorRed))}
		if rgb, ok := cdb.CueColor(code); ok && c.ColorRed == nil && c.ColorGreen == nil && c.ColorBlue == nil {
			out.Color.Red, out.Color.Green, out.Color.Blue = rgb[0], rgb[1], rgb[2]
		}
		if number(c.ColorCode) == 0 {
			out.ColorID = 0
		}
	}
	if c.Comment != nil {
		out.Comment = *c.Comment
	}
	if end := number(c.LoopTimeMs); end > 0 {
		out.LoopMs = uint32(end)
	}
	return out
}
