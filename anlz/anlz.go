package anlz

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

const (
	NoLoop = 0xffffffff

	cueLoop     = 2
	cuePoint    = 1
	entrySize   = 0x58
	fileHeader  = 28
	firstInEXT  = 4
	minTag      = 12
	pointSize   = 0x38
	vbrSize     = 1600
	waveHeader  = 20
	waveHeights = 0x1f
)

var (
	Exts = []string{"DAT", "EXT", "2EX"}

	be     = binary.BigEndian
	layout = map[string][]string{
		"2EX": {"PPTH", "PWV7", "PWV6", "PWVC"},
		"DAT": {"PPTH", "PVBR", "PQTZ", "PWAV", "PWV2", "PCOB"},
		"EXT": {"PPTH", "PWV3", "PCOB", "PCO2", "PQT2", "PWV5", "PWV4", "PSSI"},
	}
	phraseMask = []byte{0xcb, 0xe1, 0xee, 0xfa, 0xe5, 0xee, 0xad, 0xee, 0xe9, 0xd2, 0xe9, 0xeb, 0xe1, 0xe9, 0xf3, 0xe8, 0xe9, 0xf4, 0xe1}
	skipped    = map[string][]string{"EXT": {"PQTZ"}}
)

type Color struct{ Blue, Code, Green, Red byte }

// ! A Cue is a memory cue when Hot is 0, and otherwise hot cue A (1) to H (8). LoopMs is NoLoop for a
// ! cue that isn't a loop.
type Cue struct {
	Color       Color
	ColorID     byte
	Comment     string
	Denominator uint16
	Hot         uint32
	LoopMs      uint32
	Numerator   uint16
	TimeMs      uint32
}

type tag struct {
	data []byte
	name string
}

// ! Dir is the folder rekordbox keeps the analysis of a drive's audio file in. The path starts with a slash.
func Dir(audio string) string {
	var h uint32
	for _, c := range audio {
		h = h*0x34F5501D + uint32(c)*0x93B6
	}
	h %= 0x30D43
	p := ((((h>>2&0x4000|h&0x2000)>>3)|h&0x200)>>1 | h&0xC0) >> 3
	p = (p|h&4)>>1 | h&1
	return fmt.Sprintf("PIONEER/USBANLZ/P%03X/%08X", p, h)
}

func parse(b []byte) ([]tag, error) {
	if len(b) < minTag || string(b[:4]) != "PMAI" {
		return nil, errors.New("anlz: not an analysis file")
	}
	var out []tag
	for off := int(be.Uint32(b[4:])); off < len(b); {
		if off+minTag > len(b) {
			return nil, errors.Newf("anlz: tag at %d overruns the file", off)
		}
		header, n := int(be.Uint32(b[off+4:])), int(be.Uint32(b[off+8:]))
		if header < minTag || n < header || off+n > len(b) {
			return nil, errors.Newf("anlz: tag at %d of %d bytes overruns the file", off, n)
		}
		out = append(out, tag{data: b[off : off+n], name: string(b[off : off+4])})
		off += n
	}
	return out, nil
}

// ! Rewrite makes a player-ready file out of the analysis saved in a library: it names the audio file on the
// ! drive, holds these cues and keeps the grid, waveforms and phrases. A cue without a color takes
// ! the one it has in the saved file, if it is there.
func Rewrite(saved []byte, ext, audio string, cues []Cue, vbr []byte) ([]byte, error) {
	order, ok := layout[ext]
	if !ok {
		return nil, errors.Newf("anlz: unknown extension %q", ext)
	}
	tags, err := parse(saved)
	if err != nil {
		return nil, err
	}
	kept := map[string][]byte{}
	var rest []byte
	for _, t := range tags {
		switch {
		case slices.Contains([]string{"PCO2", "PCOB", "PPTH"}, t.name), slices.Contains(skipped[ext], t.name):
		case slices.Contains(order, t.name):
			kept[t.name] = t.data
		default:
			rest = append(rest, t.data...)
		}
	}
	hot, memory := split(paint(cues, tags))
	kept["PPTH"] = pathTag(audio)
	switch ext {
	case "DAT":
		first := slices.DeleteFunc(slices.Clone(hot), func(c Cue) bool { return c.Hot >= firstInEXT })
		kept["PCOB"] = append(points(1, first), points(0, memory)...)
		if len(vbr) > 0 || kept["PVBR"] == nil {
			kept["PVBR"] = vbrTag(vbr)
		}
		kept["PWAV"] = raise(kept["PWAV"])
	case "EXT":
		last := slices.DeleteFunc(slices.Clone(hot), func(c Cue) bool { return c.Hot < firstInEXT })
		kept["PCOB"] = append(points(1, last), points(0, nil)...)
		kept["PSSI"] = mask(kept["PSSI"])
		kept["PCO2"] = append(entries(1, hot), entries(0, memory)...)
	}
	var body []byte
	for _, name := range order {
		body = append(body, kept[name]...)
	}
	return file(append(body, rest...)), nil
}

func file(body []byte) []byte {
	b := make([]byte, fileHeader, fileHeader+len(body))
	copy(b, "PMAI")
	be.PutUint32(b[4:], fileHeader)
	be.PutUint32(b[8:], uint32(fileHeader+len(body)))
	be.PutUint32(b[12:], 1)
	be.PutUint32(b[16:], 0x10000)
	be.PutUint32(b[20:], 0x10000)
	return append(b, body...)
}

func newTag(name string, header int, body []byte) []byte {
	b := append([]byte(name), 0, 0, 0, 0, 0, 0, 0, 0)
	be.PutUint32(b[4:], uint32(header))
	be.PutUint32(b[8:], uint32(minTag+len(body)))
	return append(b, body...)
}

func wide(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = be.AppendUint16(b, u)
	}
	return b
}

func narrow(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = be.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}

func pathTag(audio string) []byte {
	p := append(wide(audio), 0, 0)
	return newTag("PPTH", 16, append(be.AppendUint32(nil, uint32(len(p))), p...))
}

func vbrTag(vbr []byte) []byte {
	b := make([]byte, 4+vbrSize+4)
	copy(b[4:4+vbrSize], vbr)
	return newTag("PVBR", 16, b)
}

// ! raise lifts silent columns by a pixel: CDJ-3000 firmware 3.22 and 3.30 analyze a track again when its
// ! preview has a column of height zero.
func raise(wave []byte) []byte {
	if len(wave) < waveHeader {
		return wave
	}
	out := slices.Clone(wave)
	for i := waveHeader; i < len(out); i++ {
		if out[i]&waveHeights == 0 {
			out[i]++
		}
	}
	return out
}

// ! mask scrambles the phrases as rekordbox does on a drive but not on a computer.
func mask(phrases []byte) []byte {
	const countAt, moodAt, moods = 16, 18, 3
	if len(phrases) < moodAt+2 || be.Uint16(phrases[moodAt:]) > moods {
		return phrases
	}
	out, count := slices.Clone(phrases), be.Uint16(phrases[countAt:])
	for i := range out[moodAt:] {
		out[moodAt+i] ^= phraseMask[i%len(phraseMask)] + byte(count)
	}
	return out
}

func split(cues []Cue) (hot, memory []Cue) {
	for _, c := range cues {
		if c.Hot > 0 {
			hot = append(hot, c)
		} else {
			memory = append(memory, c)
		}
	}
	slices.SortStableFunc(hot, func(a, b Cue) int { return cmp.Compare(a.Hot, b.Hot) })
	slices.SortStableFunc(memory, func(a, b Cue) int { return cmp.Compare(a.TimeMs, b.TimeMs) })
	return hot, memory
}

func paint(cues []Cue, saved []tag) []Cue {
	type at struct{ hot, time uint32 }
	colors := map[at]Color{}
	for _, t := range saved {
		if t.name != "PCO2" || len(t.data) < waveHeader {
			continue
		}
		eachTag(t.data[waveHeader:], func(name string, _ int, entry []byte) {
			if c, ok := extendedCue(name, entry); ok && c.ColorCode != nil {
				old := FromCDB(c)
				colors[at{hot: old.Hot, time: old.TimeMs}] = old.Color
			}
		})
	}
	out := slices.Clone(cues)
	for i, c := range out {
		if c.Color == (Color{}) {
			out[i].Color = colors[at{hot: c.Hot, time: c.TimeMs}]
		}
	}
	return out
}

func kind(c Cue) byte {
	if c.LoopMs != NoLoop {
		return cueLoop
	}
	return cuePoint
}

func points(list uint32, cues []Cue) []byte {
	b := be.AppendUint32(nil, list)
	b = be.AppendUint32(b, uint32(len(cues)))
	if list == 1 || len(cues) == 0 {
		b = be.AppendUint32(b, 0xffffffff)
	} else {
		b = be.AppendUint32(b, uint32(len(cues)-1))
	}
	for i, c := range cues {
		before, after := uint16(0xffff), uint16(0xffff)
		if list == 0 {
			before, after = uint16(i-1), uint16(i+1)
			if i == len(cues)-1 {
				after = 0xffff
			}
		}
		e := make([]byte, pointSize)
		copy(e, "PCPT")
		be.PutUint32(e[0x04:], 0x1c)
		be.PutUint32(e[0x08:], pointSize)
		be.PutUint32(e[0x0c:], c.Hot)
		be.PutUint32(e[0x14:], 0x10000)
		be.PutUint16(e[0x18:], before)
		be.PutUint16(e[0x1a:], after)
		e[0x1c] = kind(c)
		be.PutUint16(e[0x1e:], 1000)
		be.PutUint32(e[0x20:], c.TimeMs)
		be.PutUint32(e[0x24:], c.LoopMs)
		b = append(b, e...)
	}
	return newTag("PCOB", 24, b)
}

func entries(list uint32, cues []Cue) []byte {
	b := be.AppendUint32(nil, list)
	b = be.AppendUint16(b, uint16(len(cues)))
	b = append(b, 0, 0)
	for _, c := range cues {
		var comment []byte
		if c.Comment != "" {
			comment = append(wide(c.Comment), 0, 0)
		}
		e := make([]byte, (entrySize+len(comment)+3)&^3)
		copy(e, "PCP2")
		be.PutUint32(e[0x04:], 0x10)
		be.PutUint32(e[0x08:], uint32(len(e)))
		be.PutUint32(e[0x0c:], c.Hot)
		e[0x10] = kind(c)
		be.PutUint16(e[0x12:], 1000)
		be.PutUint32(e[0x14:], c.TimeMs)
		be.PutUint32(e[0x18:], c.LoopMs)
		e[0x1c], e[0x1d] = c.ColorID, 1
		be.PutUint16(e[0x24:], c.Numerator)
		be.PutUint16(e[0x26:], c.Denominator)
		be.PutUint32(e[0x28:], uint32(len(comment)))
		copy(e[0x2c:], comment)
		copy(e[0x2c+len(comment):], []byte{c.Color.Code, c.Color.Red, c.Color.Green, c.Color.Blue})
		b = append(b, e...)
	}
	return newTag("PCO2", 20, b)
}

// ! Audio is the path of the audio file that an analysis file belongs to.
func Audio(b []byte) (string, error) {
	tags, err := parse(b)
	if err != nil {
		return "", err
	}
	for _, t := range tags {
		if t.name == "PPTH" && len(t.data) >= 16 {
			return path.Clean(narrow(t.data[16:])), nil
		}
	}
	return "", errors.New("anlz: no audio path")
}
