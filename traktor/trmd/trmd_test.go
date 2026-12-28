package trmd_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB/traktor/trmd"
	"github.com/DEADBA5E/CDB/traktor/trmd/trmdtest"
	"github.com/stretchr/testify/require"
)

func sample() trmd.Analysis {
	return trmd.Analysis{
		Analyzed:   2.5,
		BPM:        124.75,
		BPMQuality: 1,
		Cues: []trmd.Cue{
			{HotCue: 0, Name: "AutoGrid", Repeats: -1, Start: 129.479, Type: trmd.CueTypeGrid},
			{DisplayOrder: 1, HotCue: 3, Len: 3840.0307, Name: "Drop ♫", Repeats: -1, Start: 39451.4947, Type: trmd.CueTypeLoop},
			{HotCue: -1, Name: "n.n.", Repeats: -1, Start: 62210.615, Type: trmd.CueTypeCue},
		},
		Key:       new(int64(14)),
		Modified:  time.Date(2016, 8, 9, 0, 0, 0, 0, time.UTC),
		Peak:      -0.5,
		Perceived: 2.5,
		Playtime:  349,
		Version:   7,
	}
}

func TestDecode(t *testing.T) {
	t.Run("fields", func(t *testing.T) {
		a, err := trmd.Decode(trmdtest.Encode(sample()))
		require.NoError(t, err)
		require.Equal(t, sample(), a)
	})
	t.Run("absent fields", func(t *testing.T) {
		root := trmdtest.Chunk{Children: []trmdtest.Chunk{{Children: []trmdtest.Chunk{{Data: trmdtest.Float(128), ID: "HBPM"}}, ID: "DATA"}}, ID: "TRMD"}
		a, err := trmd.Decode(root.Bytes())
		require.NoError(t, err)
		require.Equal(t, trmd.Analysis{BPM: 128}, a)
	})
	t.Run("not a date", func(t *testing.T) {
		root := trmdtest.Chunk{Children: []trmdtest.Chunk{{Children: []trmdtest.Chunk{{Data: []byte{31, 2, 0xE0, 0x07}, ID: "FMOD"}}, ID: " HDR"}}, ID: "TRMD"}
		a, err := trmd.Decode(root.Bytes())
		require.NoError(t, err)
		require.True(t, a.Modified.IsZero())
	})
	t.Run("damaged", func(t *testing.T) {
		good := trmdtest.Encode(sample())
		leaf := func(id string, data []byte) []byte {
			return trmdtest.Chunk{Children: []trmdtest.Chunk{{Children: []trmdtest.Chunk{{Data: data, ID: id}}, ID: "DATA"}}, ID: "TRMD"}.Bytes()
		}
		cue := trmdtest.Cues(sample().Cues[:1])
		for name, b := range map[string][]byte{
			"CUEP without count": leaf("CUEP", []byte{1}),
			"another root":       trmdtest.Chunk{Data: []byte{1}, ID: "TRMX"}.Bytes(),
			"bytes after cues":   leaf("CUEP", append(cue, 0)),
			"cue cut short":      leaf("CUEP", cue[:len(cue)-1]),
			"cut short":          good[:100],
			"empty":              nil,
			"size past parent":   binary.LittleEndian.AppendUint32(append([]byte("DMRT"), 0xFF, 0xFF, 0xFF, 0x7F), 0),
			"text past its end":  leaf("CUEP", append(binary.LittleEndian.AppendUint32(nil, 1), append([]byte{1, 0, 0, 0, 0xFF, 0, 0, 0}, make([]byte, 40)...)...)),
			"too many children":  binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32([]byte("DMRT"), 12), 2),
			"too many cues":      leaf("CUEP", binary.LittleEndian.AppendUint32(nil, 1000)),
			"wrong number size":  leaf("HBPM", []byte{1, 2}),
		} {
			t.Run(name, func(t *testing.T) {
				_, err := trmd.Decode(b)
				require.ErrorIs(t, err, trmd.ErrFormat)
			})
		}
	})
	t.Run("nested too deep", func(t *testing.T) {
		c := trmdtest.Chunk{Data: []byte{1}, ID: "LEAF"}
		for range 20 {
			c = trmdtest.Chunk{Children: []trmdtest.Chunk{c}, ID: "NEST"}
		}
		_, err := trmd.Decode(trmdtest.Chunk{Children: []trmdtest.Chunk{c}, ID: "TRMD"}.Bytes())
		require.ErrorIs(t, err, trmd.ErrFormat)
	})
}

func FuzzDecode(f *testing.F) {
	f.Add(trmdtest.Encode(sample()))
	f.Add(trmdtest.MP3(trmdtest.Encode(sample())))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = trmd.Decode(b)
		_, _ = trmd.Find(bytes.NewReader(b))
	})
}

type frame struct {
	body  []byte
	flags byte
	id    string
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}
}

func unsync(b []byte) []byte {
	var out []byte
	for i, c := range b {
		out = append(out, c)
		if c == 0xFF && (i+1 == len(b) || b[i+1] == 0 || b[i+1]&0xE0 == 0xE0) {
			out = append(out, 0)
		}
	}
	return out
}

// ! tag is an ID3v2 tag of version 3 or 4 with the frames, whose bodies are already as the flags say.
func tag(version, flags byte, extended []byte, frames ...frame) []byte {
	body := append([]byte{}, extended...)
	for _, f := range frames {
		size := binary.BigEndian.AppendUint32(nil, uint32(len(f.body)))
		if version == 4 {
			size = syncsafe(len(f.body))
		}
		body = append(append(append(body, f.id...), size...), 0, f.flags)
		body = append(body, f.body...)
	}
	body = append(body, make([]byte, 64)...)
	if flags&0x80 != 0 && version == 3 {
		body = unsync(body)
	}
	return append(append([]byte{'I', 'D', '3', version, 0, flags}, syncsafe(len(body))...), body...)
}

// ! plainSizes marks an ID3v2.3 tag as 2.4, as some writers do, which leaves its frame sizes plain.
func plainSizes(b []byte) []byte {
	b[3] = 4
	return b
}

func priv(owner string, data []byte) []byte {
	return append([]byte(owner+"\x00"), data...)
}

func TestFind(t *testing.T) {
	data := trmdtest.Encode(sample())
	require.NotEqual(t, len(data), len(unsync(data)), "the sample has bytes that unsynchronization changes")
	text := frame{body: append([]byte{0}, "Title"...), id: "TIT2"}
	plain := priv("TRAKTOR4", data)
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	_, err := w.Write(plain)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	compressed := z.Bytes()
	var other bytes.Buffer
	w = zlib.NewWriter(&other)
	_, err = w.Write(priv("other", bytes.Repeat([]byte("other data "), 1000)))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	damagedAfterOwner := other.Bytes()[:other.Len()/2]
	t.Run("found", func(t *testing.T) {
		for name, b := range map[string][]byte{
			"ID3v2.3":                      tag(3, 0, nil, text, frame{body: plain, id: "PRIV"}),
			"ID3v2.3 compressed":           tag(3, 0, nil, frame{body: append(binary.BigEndian.AppendUint32(nil, uint32(len(plain))), compressed...), flags: 0x80, id: "PRIV"}),
			"ID3v2.3 extended header":      tag(3, 0x40, []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}, frame{body: plain, id: "PRIV"}),
			"ID3v2.3 unsynchronized":       tag(3, 0x80, nil, text, frame{body: plain, id: "PRIV"}),
			"ID3v2.4":                      trmdtest.MP3(data),
			"ID3v2.4 compressed":           tag(4, 0, nil, frame{body: append(syncsafe(len(plain)), compressed...), flags: 0x09, id: "PRIV"}),
			"ID3v2.4 extended header":      tag(4, 0x40, []byte{0, 0, 0, 6, 1, 0}, frame{body: plain, id: "PRIV"}),
			"ID3v2.4 grouped":              tag(4, 0, nil, frame{body: append([]byte{7}, plain...), flags: 0x40, id: "PRIV"}),
			"ID3v2.4 plain 300, UTF-16":    plainSizes(tag(3, 0, nil, frame{body: append([]byte{1, 0xFF, 0xFE}, append(bytes.Repeat([]byte("X\x00"), 148), 0, 0)...)[:300], id: "TIT2"}, frame{body: plain, id: "PRIV"})),
			"ID3v2.4 plain 300, capitals":  plainSizes(tag(3, 0, nil, frame{body: append([]byte{0}, bytes.Repeat([]byte("X"), 299)...), id: "TIT2"}, frame{body: plain, id: "PRIV"})),
			"ID3v2.4 plain size of 300":    plainSizes(tag(3, 0, nil, frame{body: append([]byte{0}, bytes.Repeat([]byte("x"), 299)...), id: "TIT2"}, frame{body: plain, id: "PRIV"})),
			"ID3v2.4 plain sizes":          plainSizes(tag(3, 0, nil, text, frame{body: plain, id: "PRIV"})),
			"ID3v2.4 unsynchronized frame": tag(4, 0, nil, frame{body: append(syncsafe(len(plain)), unsync(plain)...), flags: 0x03, id: "PRIV"}),
			"ID3v2.4 unsynchronized tag":   tag(4, 0x80, nil, frame{body: unsync(plain), id: "PRIV"}),
			"another owner first":          tag(4, 0, nil, frame{body: priv("other", []byte{1, 2}), id: "PRIV"}, frame{body: plain, id: "PRIV"}),
			"another owner first, damaged": tag(4, 0, nil, frame{body: damagedAfterOwner, flags: 0x08, id: "PRIV"}, frame{body: plain, id: "PRIV"}),
		} {
			t.Run(name, func(t *testing.T) {
				got, err := trmd.Find(bytes.NewReader(b))
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})
	t.Run("none", func(t *testing.T) {
		overstated := append(tag(3, 0, nil, text)[:26:26], append([]byte{0xFF, 0xFB, 0x90, 0x64, 0, 0x0F, 0xF0, 0}, make([]byte, 20)...)...)
		copy(overstated[6:10], syncsafe(26))
		for name, b := range map[string][]byte{
			"ID3v2.2":                     {'I', 'D', '3', 2, 0, 0, 0, 0, 0, 10, 'T', 'T', '2', 0, 0, 1, 0, 0, 0, 0},
			"another owner":               tag(4, 0, nil, frame{body: priv("other", data), id: "PRIV"}),
			"audio inside the tag's size": overstated,
			"empty":                       nil,
			"encrypted":                   tag(4, 0, nil, frame{body: plain, flags: 0x04, id: "PRIV"}),
			"no PRIV":                     tag(4, 0, nil, text),
			"no tag":                      []byte("RIFF....WAVE"),
		} {
			t.Run(name, func(t *testing.T) {
				_, err := trmd.Find(bytes.NewReader(b))
				require.ErrorIs(t, err, trmd.ErrNone)
			})
		}
	})
	t.Run("unread", func(t *testing.T) {
		for name, s := range map[string]*sparse{"a big frame before the data": pictureFirst(data, 16<<20)} {
			t.Run(name, func(t *testing.T) {
				got, err := trmd.Find(s)
				require.NoError(t, err)
				require.Equal(t, data, got)
				require.Less(t, s.read, int64(64<<10))
			})
		}
	})
	t.Run("damaged", func(t *testing.T) {
		long := tag(4, 0, nil, text)
		copy(long[14:18], syncsafe(1000))
		unsyncedLong := tag(3, 0x80, nil, text)
		copy(unsyncedLong[14:18], []byte{0, 0, 3, 0xE8})
		for name, b := range map[string][]byte{
			"compression":                                 tag(4, 0, nil, frame{body: append(syncsafe(10), 1, 2, 3), flags: 0x09, id: "PRIV"}),
			"extended header cut short":                   {'I', 'D', '3', 3, 0, 0x40, 0, 0, 0, 2, 0, 0},
			"extended header past the end":                tag(3, 0x40, []byte{0, 0, 1, 0}),
			"extended header too small":                   tag(4, 0x40, []byte{0, 0, 0, 2, 1, 0}, text),
			"extended size not syncsafe":                  tag(4, 0x40, []byte{0, 0, 0x80, 6, 1, 0}, text),
			"file cut short":                              tag(4, 0, nil, text)[:20],
			"frame past the end of an unsynchronized tag": unsyncedLong,
			"frame past the end of the tag":               long,
		} {
			t.Run(name, func(t *testing.T) {
				_, err := trmd.Find(bytes.NewReader(b))
				require.ErrorIs(t, err, trmd.ErrFormat)
			})
		}
	})
}

// ! sparse is size bytes that are zero but for head at the start and tail at the end, and counts the bytes read.
type sparse struct {
	head, tail []byte
	read, size int64
}

func (s *sparse) ReadAt(p []byte, off int64) (int, error) {
	if off >= s.size {
		return 0, io.EOF
	}
	n := min(int64(len(p)), s.size-off)
	clear(p[:n])
	copy(p, s.head[min(off, int64(len(s.head))):])
	if at := s.size - int64(len(s.tail)); off+n > at {
		copy(p[max(at-off, 0):n], s.tail[max(off-at, 0):])
	}
	s.read += n
	if n < int64(len(p)) {
		return int(n), io.EOF
	}
	return int(n), nil
}

// ! pictureFirst is an ID3v2.4 tag of a picture frame of size bytes and then the PRIV frame of data.
func pictureFirst(data []byte, size int) *sparse {
	head := append(append([]byte("APIC"), syncsafe(size)...), 0, 0)
	tail := append(append([]byte("PRIV"), syncsafe(len(priv("TRAKTOR4", data)))...), 0, 0)
	tail = append(tail, priv("TRAKTOR4", data)...)
	body := len(head) + size + len(tail)
	return &sparse{head: append(append([]byte{'I', 'D', '3', 4, 0, 0}, syncsafe(body)...), head...), size: int64(10 + body), tail: tail}
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.mp3")
	t.Run("with data", func(t *testing.T) {
		require.NoError(t, os.WriteFile(file, trmdtest.MP3(trmdtest.Encode(sample())), 0o644))
		a, err := trmd.ReadFile(file)
		require.NoError(t, err)
		require.Equal(t, sample(), a)
	})
	t.Run("without", func(t *testing.T) {
		require.NoError(t, os.WriteFile(file, []byte("audio"), 0o644))
		_, err := trmd.ReadFile(file)
		require.ErrorIs(t, err, trmd.ErrNone)
	})
	t.Run("missing", func(t *testing.T) {
		_, err := trmd.ReadFile(filepath.Join(dir, "gone.mp3"))
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}
