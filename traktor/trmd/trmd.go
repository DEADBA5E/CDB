// ! Package trmd reads the analysis that Traktor keeps inside an audio file, in an ID3v2 PRIV frame owned by
// ! TRAKTOR4. It depends on nothing else in CDB.
// !
// ! The frame's data is a tree of chunks. Each chunk is a 12-byte header and its payload: the chunk's four-letter
// ! id with its bytes reversed, so TRMD is stored as "DMRT"; the payload size in bytes as a little-endian
// ! uint32; and the number of child chunks, a little-endian uint32. A chunk with children holds only them, one
// ! after another. The root is TRMD, with HDR (CHKS, FMOD, VRSN) and DATA, whose leaves mirror the ENTRY of a
// ! collection.nml. Zero bytes of padding can follow the root.
// !
// ! The layout follows hellricer's "Decoding the TRAKTOR4 field"
// ! (https://hellricer.github.io/2021/05/05/decoding-traktor4-field.html) and semohr's tagtor
// ! (https://pypi.org/project/tagtor/). Every field read here was checked against the collection.nml that
// ! Traktor wrote for the same files. DATA also has the track's tags (TIT2, TPE1, TALB and others) and
// ! these, which are left out: CHKS, a checksum; AUID, the fingerprint the NML has as AUDIO_ID; ARTW, a
// ! cover thumbnail; STRP, an overview waveform; TRNS and TRN3, which hold transients; and FLGS and SYNC, whose
// ! values don't match the NML's.
package trmd

import (
	"encoding/binary"
	"math"
	"time"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

var ErrFormat = errors.New("trmd: not Traktor data")

// ! Cue types, as in a CUE_V2 TYPE of collection.nml.
const (
	CueTypeCue int64 = iota
	CueTypeFadeIn
	CueTypeFadeOut
	CueTypeLoad
	CueTypeGrid
	CueTypeLoop
)

// ! Analysis is what the data says of the track. A number Traktor didn't write is 0, Modified the zero time when
// ! it has none, and Key nil. A beat grid is the cues of type CueTypeGrid, each a downbeat, at the tempo of BPM.
type Analysis struct {
	// ! Analyzed, Peak and Perceived are LOUDNESS ANALYZED_DB, PEAK_DB and PERCEIVED_DB, in decibels.
	Analyzed float64
	BPM      float64
	// ! BPMQuality is from 0 to 1; the NML writes it times 100.
	BPMQuality float64
	Cues       []Cue
	// ! Key is the MUSICAL_KEY VALUE: 0 to 11 for C to B major, 12 to 23 for C to B minor.
	Key *int64
	// ! Modified is HDR/FMOD, the MODIFIED_DATE of the entry when Traktor wrote the data.
	Modified  time.Time
	Peak      float64
	Perceived float64
	// ! Playtime is the length of the track in seconds rounded up, as PLAYTIME.
	Playtime int64
	// ! Version is HDR/VRSN, such as 3, 4 or 7.
	Version int64
}

// ! A Cue is a CUE_V2 of collection.nml. Start and Len are in milliseconds; HotCue is the slot from 0, or -1
// ! when it has none; Repeats is -1 for a cue that doesn't repeat.
type Cue struct {
	DisplayOrder int64
	HotCue       int64
	Len          float64
	Name         string
	Repeats      int64
	Start        float64
	Type         int64
}

type chunk struct {
	children []chunk
	data     []byte
	id       string
}

const (
	headerSize = 12
	maxDepth   = 8
)

func damagedf(format string, args ...any) error {
	return errors.Newf("%w: "+format, append([]any{ErrFormat}, args...)...)
}

// ! Decode reads the data of a TRAKTOR4 PRIV frame, without its owner.
func Decode(b []byte) (Analysis, error) {
	root, _, err := parse(b, 0)
	if err != nil {
		return Analysis{}, err
	}
	if root.id != "TRMD" {
		return Analysis{}, damagedf("it starts with %q, not TRMD", root.id)
	}
	var a Analysis
	for _, c := range root.children {
		switch c.id {
		case " HDR":
			err = a.header(c.children)
		case "DATA":
			err = a.fields(c.children)
		}
		if err != nil {
			return Analysis{}, err
		}
	}
	return a, nil
}

func parse(b []byte, depth int) (chunk, int, error) {
	if len(b) < headerSize {
		return chunk{}, 0, damagedf("a chunk is cut short")
	}
	c := chunk{id: string([]byte{b[3], b[2], b[1], b[0]})}
	size, count := binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint32(b[8:])
	if uint64(size) > uint64(len(b)-headerSize) {
		return chunk{}, 0, damagedf("chunk %q has %d bytes, more than its parent", c.id, size)
	}
	end := headerSize + int(size)
	c.data = b[headerSize:end]
	if count == 0 {
		return c, end, nil
	}
	if depth >= maxDepth {
		return chunk{}, 0, damagedf("chunks nested too deep")
	}
	if uint64(count) > uint64(size/headerSize) {
		return chunk{}, 0, damagedf("chunk %q has %d children in %d bytes", c.id, count, size)
	}
	rest := c.data
	for range count {
		child, n, err := parse(rest, depth+1)
		if err != nil {
			return chunk{}, 0, err
		}
		c.children = append(c.children, child)
		rest = rest[n:]
	}
	return c, end, nil
}

func (a *Analysis) header(cs []chunk) error {
	for _, c := range cs {
		var err error
		switch c.id {
		case "FMOD":
			a.Modified, err = date(c)
		case "VRSN":
			a.Version, err = integer(c)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *Analysis) fields(cs []chunk) error {
	floats := map[string]*float64{"ANDB": &a.Analyzed, "BPMQ": &a.BPMQuality, "HBPM": &a.BPM, "PCDB": &a.Perceived, "PKDB": &a.Peak}
	for _, c := range cs {
		var err error
		switch p, ok := floats[c.id]; {
		case ok:
			*p, err = float(c)
		case c.id == "TLEN":
			a.Playtime, err = integer(c)
		case c.id == "MKEY":
			var k int64
			if k, err = integer(c); err == nil {
				a.Key = &k
			}
		case c.id == "CUEP":
			a.Cues, err = cues(c.data)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func word(c chunk) (uint32, error) {
	if len(c.data) != 4 {
		return 0, damagedf("%s has %d bytes, not 4", c.id, len(c.data))
	}
	return binary.LittleEndian.Uint32(c.data), nil
}

func integer(c chunk) (int64, error) {
	w, err := word(c)
	return int64(int32(w)), err
}

func float(c chunk) (float64, error) {
	w, err := word(c)
	return float64(math.Float32frombits(w)), err
}

// ! date reads a day, a month and a little-endian year of two bytes. It is the zero time when it isn't a date.
func date(c chunk) (time.Time, error) {
	if _, err := word(c); err != nil {
		return time.Time{}, err
	}
	day, month, year := int(c.data[0]), time.Month(c.data[1]), int(binary.LittleEndian.Uint16(c.data[2:]))
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if year == 0 || t.Day() != day || t.Month() != month {
		return time.Time{}, nil
	}
	return t, nil
}

// ! utf16le reads a little-endian uint32 count of UTF-16 code units and then the units, little-endian.
func utf16le(b []byte) (string, int, error) {
	if len(b) < 4 {
		return "", 0, damagedf("a text is cut short")
	}
	n := binary.LittleEndian.Uint32(b)
	if uint64(n) > uint64((len(b)-4)/2) {
		return "", 0, damagedf("a text of %d characters is cut short", n)
	}
	units := make([]uint16, n)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[4+2*i:])
	}
	return string(utf16.Decode(units)), 4 + 2*int(n), nil
}

// ! minCue is the size of a cue with no name.
const minCue = 4 + 4 + 4 + 4 + 8 + 8 + 4 + 4

// ! cues reads a little-endian uint32 count and then each cue: a uint32 that is always 1, the name as text,
// ! DISPL_ORDER and TYPE as int32, START and LEN as float64, and REPEATS and HOTCUE as int32.
func cues(b []byte) ([]Cue, error) {
	if len(b) < 4 {
		return nil, damagedf("CUEP is cut short")
	}
	n := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if uint64(n) > uint64(len(b)/minCue) {
		return nil, damagedf("CUEP has %d cues in %d bytes", n, len(b))
	}
	out := make([]Cue, 0, n)
	for range n {
		if len(b) < minCue {
			return nil, damagedf("a cue is cut short")
		}
		name, k, err := utf16le(b[4:])
		if err != nil {
			return nil, err
		}
		b = b[4+k:]
		if len(b) < minCue-8 {
			return nil, damagedf("a cue is cut short")
		}
		le := binary.LittleEndian
		out = append(out, Cue{
			DisplayOrder: int64(int32(le.Uint32(b))),
			HotCue:       int64(int32(le.Uint32(b[28:]))),
			Len:          math.Float64frombits(le.Uint64(b[16:])),
			Name:         name,
			Repeats:      int64(int32(le.Uint32(b[24:]))),
			Start:        math.Float64frombits(le.Uint64(b[8:])),
			Type:         int64(int32(le.Uint32(b[4:]))),
		})
		b = b[minCue-8:]
	}
	if len(b) != 0 {
		return nil, damagedf("CUEP has %d bytes after its cues", len(b))
	}
	return out, nil
}
