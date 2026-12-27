package anlz_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/anlz"
)

const audio = "/Contents/Test/Café.mp3"

func saved(t *testing.T, ext string) []byte {
	t.Helper()
	b, err := os.ReadFile("../cdbtest/click/ANLZ0000." + ext)
	require.NoError(t, err)
	return b
}

func tags(t *testing.T, b []byte) (names []string, data map[string][][]byte) {
	t.Helper()
	data = map[string][][]byte{}
	require.Equal(t, len(b), int(binary.BigEndian.Uint32(b[8:])))
	for off := 28; off < len(b); {
		n := int(binary.BigEndian.Uint32(b[off+8:]))
		name := string(b[off : off+4])
		names, data[name] = append(names, name), append(data[name], b[off:off+n])
		off += n
	}
	return names, data
}

func TestDir(t *testing.T) {
	t.Run("rekordbox", func(t *testing.T) {
		for _, tc := range []struct{ name, path, want string }{
			{name: "hard coded", path: "/Contents/make_test_stick/Test stick/01 Grid 128 Am.mp3", want: "PIONEER/USBANLZ/P008/00000088"},
			{name: "long", path: "/Contents/Various Artists/The WIRED CD _ Rip. Sample. Mash. Share_/12.mp3", want: "PIONEER/USBANLZ/P03F/000022D7"},
		} {
			t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, anlz.Dir(tc.path)) })
		}
	})
}

// ! TestRekordbox makes the analysis files that rekordbox wrote again. Only the places of the hot cues inside the MP3
// ! differ, which an export doesn't know, and the order that the hot cues are in.
func TestRekordbox(t *testing.T) {
	const dir = "../testdata/wired"
	var cues []anlz.Cue
	for i, ms := range []uint32{142, 114_996, 147_812, 328_297} {
		cues = append(cues, anlz.Cue{Comment: "CUE(Auto)", Hot: uint32(i + 1), LoopMs: anlz.NoLoop, TimeMs: ms})
	}
	t.Run("files", func(t *testing.T) {
		for _, tc := range []struct{ ext string }{{ext: "2EX"}, {ext: "DAT"}, {ext: "EXT"}} {
			t.Run(tc.ext, func(t *testing.T) {
				ext := tc.ext
				want, err := os.ReadFile(filepath.Join(dir, "PIONEER/USBANLZ/P03F/000022D7/ANLZ0000."+ext))
				require.NoError(t, err)
				audio, err := anlz.Audio(want)
				require.NoError(t, err)
				got, err := anlz.Rewrite(want, ext, audio, cues, nil)
				require.NoError(t, err)
				require.Len(t, got, len(want))
				require.Equal(t, points(t, want), points(t, got))
				wantNames, w := tags(t, want)
				gotNames, g := tags(t, got)
				require.Equal(t, wantNames, gotNames)
				delete(w, "PCO2")
				delete(w, "PCOB")
				for name := range w {
					require.Equal(t, w[name], g[name], name)
				}
			})
		}
	})
}

// ! points has every cue of an analysis file by its list and hot cue, without its place inside an MP3.
func points(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	const inMP3 = 0x28
	out := map[string][]byte{}
	_, data := tags(t, b)
	for name, header := range map[string]int{"PCO2": 20, "PCOB": 24} {
		for list, d := range data[name] {
			out[fmt.Sprint(name, list)] = d[12:header]
			for d = d[header:]; len(d) > 0; {
				n := binary.BigEndian.Uint32(d[8:])
				c := bytes.Clone(d[:n])
				if name == "PCOB" {
					clear(c[inMP3:])
				}
				out[fmt.Sprint(name, list, " cue ", binary.BigEndian.Uint32(d[12:]))] = c
				d = d[n:]
			}
		}
	}
	return out
}

func TestRewrite(t *testing.T) {
	cues := []anlz.Cue{
		{Hot: 4, LoopMs: anlz.NoLoop, TimeMs: 4000}, {Color: anlz.Color{Code: 1, Red: 255}, Hot: 1, LoopMs: anlz.NoLoop, TimeMs: 1000},
		{Comment: "Drop", LoopMs: 9000, TimeMs: 8000}, {LoopMs: anlz.NoLoop, TimeMs: 2000},
	}
	t.Run("tags", func(t *testing.T) {
		for _, tc := range []struct {
			ext  string
			want []string
		}{
			{ext: "2EX", want: []string{"PPTH", "PWV7", "PWV6", "PWVC"}},
			{ext: "DAT", want: []string{"PPTH", "PVBR", "PQTZ", "PWAV", "PWV2", "PCOB", "PCOB"}},
			{ext: "EXT", want: []string{"PPTH", "PWV3", "PCOB", "PCOB", "PCO2", "PCO2", "PQT2", "PWV5", "PWV4", "PSSI"}},
		} {
			t.Run(tc.ext, func(t *testing.T) {
				b, err := anlz.Rewrite(saved(t, tc.ext), tc.ext, audio, cues, nil)
				require.NoError(t, err)
				names, _ := tags(t, b)
				require.Equal(t, tc.want, names)
				got, err := anlz.Audio(b)
				require.NoError(t, err)
				require.Equal(t, audio, got)
				again, err := anlz.Rewrite(b, tc.ext, audio, cues, nil)
				require.NoError(t, err)
				require.Equal(t, b, again)
			})
		}
	})
	t.Run("cues", func(t *testing.T) {
		b, err := anlz.Rewrite(saved(t, "EXT"), "EXT", audio, cues, nil)
		require.NoError(t, err)
		_, got := tags(t, b)
		counts := func(name string, at int) (out []uint16) {
			for _, d := range got[name] {
				out = append(out, binary.BigEndian.Uint16(d[at:]))
			}
			return out
		}
		require.Equal(t, []uint16{1, 0}, counts("PCOB", 18))
		require.Equal(t, []uint16{2, 2}, counts("PCO2", 16))
		memory := got["PCO2"][1]
		require.Equal(t, uint32(2000), binary.BigEndian.Uint32(memory[20+0x14:]))
		require.Equal(t, byte(2), memory[20+0x58+0x10])
		require.True(t, bytes.Contains(memory, []byte("\x00D\x00r\x00o\x00p\x00\x00")))
	})
	t.Run("loop", func(t *testing.T) {
		loop := []anlz.Cue{
			{LoopMs: anlz.NoLoop, TimeMs: 1000},
			{ColorID: 3, Denominator: 2, LoopMs: 9000, Numerator: 1, TimeMs: 8000},
			{LoopMs: anlz.NoLoop, TimeMs: 9500},
		}
		dat, err := anlz.Rewrite(saved(t, "DAT"), "DAT", audio, loop, nil)
		require.NoError(t, err)
		got := points(t, dat)
		require.Equal(t, []byte{0, 0, 0, 0, 0, 0, 0, 3, 0, 0, 0, 2}, got["PCOB1"])
		_, d := tags(t, dat)
		var links [][]byte
		for i := range loop {
			links = append(links, d["PCOB"][1][24+56*i+0x18:][:4])
		}
		require.Equal(t, [][]byte{{0xff, 0xff, 0, 1}, {0, 0, 0, 2}, {0, 1, 0xff, 0xff}}, links)
		second := d["PCOB"][1][24+56:]
		require.Equal(t, byte(2), second[0x1c])
		require.Equal(t, []uint32{8000, 9000}, []uint32{binary.BigEndian.Uint32(second[0x20:]), binary.BigEndian.Uint32(second[0x24:])})
		ext, err := anlz.Rewrite(saved(t, "EXT"), "EXT", audio, loop, nil)
		require.NoError(t, err)
		_, d = tags(t, ext)
		second = d["PCO2"][1][20+0x58:]
		require.Equal(t, []uint32{8000, 9000}, []uint32{binary.BigEndian.Uint32(second[0x14:]), binary.BigEndian.Uint32(second[0x18:])})
		require.Equal(t, []byte{3, 1}, second[0x1c:0x1e])
		require.Equal(t, []byte{0, 1, 0, 2}, second[0x24:0x28])
	})
	t.Run("phrases", func(t *testing.T) {
		const count, start = 16, 18
		key := []byte{0xcb, 0xe1, 0xee, 0xfa, 0xe5, 0xee, 0xad, 0xee, 0xe9, 0xd2, 0xe9, 0xeb, 0xe1, 0xe9, 0xf3, 0xe8, 0xe9, 0xf4, 0xe1}
		const dir = "../testdata/wired"
		want, err := os.ReadFile(filepath.Join(dir, "PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.EXT"))
		require.NoError(t, err)
		plain := bytes.Clone(want)
		at := bytes.Index(plain, []byte("PSSI"))
		for i, n := 0, int(binary.BigEndian.Uint32(plain[at+8:])); i < n-start; i++ {
			plain[at+start+i] ^= key[i%len(key)] + plain[at+count+1]
		}
		b, err := anlz.Rewrite(plain, "EXT", audio, nil, nil)
		require.NoError(t, err)
		_, w := tags(t, want)
		_, got := tags(t, b)
		require.Equal(t, w["PSSI"], got["PSSI"])
	})
	t.Run("seek table", func(t *testing.T) {
		b, err := anlz.Rewrite(saved(t, "DAT"), "DAT", audio, nil, []byte{1, 2, 3})
		require.NoError(t, err)
		_, got := tags(t, b)
		require.Len(t, got["PVBR"][0], 1620)
		require.Equal(t, []byte{1, 2, 3, 0}, got["PVBR"][0][16:20])
	})
	t.Run("colors", func(t *testing.T) {
		b, err := anlz.Rewrite(saved(t, "EXT"), "EXT", audio, cues, nil)
		require.NoError(t, err)
		plain := []anlz.Cue{{Hot: 1, LoopMs: anlz.NoLoop, TimeMs: 1000}}
		b, err = anlz.Rewrite(b, "EXT", audio, plain, nil)
		require.NoError(t, err)
		_, got := tags(t, b)
		require.Equal(t, []byte{1, 255, 0, 0}, got["PCO2"][0][20+0x2c:][:4])
	})
	t.Run("colors of short entries", func(t *testing.T) {
		be := binary.BigEndian
		var entries []byte
		for hot := range uint32(2) {
			e := make([]byte, 0x30)
			copy(e, "PCP2")
			be.PutUint32(e[4:], 0x10)
			be.PutUint32(e[8:], uint32(len(e)))
			be.PutUint32(e[0x0c:], hot+1)
			e[0x2c], e[0x2d] = 42, 255
			entries = append(entries, e...)
		}
		section := append([]byte("PCO2"), make([]byte, 16)...)
		be.PutUint32(section[4:], uint32(len(section)))
		be.PutUint32(section[8:], uint32(len(section)+len(entries)))
		file := append([]byte("PMAI"), make([]byte, 24)...)
		be.PutUint32(file[4:], uint32(len(file)))
		file = append(append(file, section...), entries...)
		be.PutUint32(file[8:], uint32(len(file)))
		b, err := anlz.Rewrite(file, "EXT", audio, []anlz.Cue{{Hot: 1, LoopMs: anlz.NoLoop}, {Hot: 2, LoopMs: anlz.NoLoop}}, nil)
		require.NoError(t, err)
		found := anlz.Cues([]cdb.AnalysisFile{{Data: b, Kind: "EXT"}})
		require.Len(t, found, 2)
		for _, c := range found {
			require.EqualValues(t, 42, *c.ColorCode)
		}
	})
	t.Run("silence", func(t *testing.T) {
		b, err := anlz.Rewrite(saved(t, "DAT"), "DAT", audio, nil, nil)
		require.NoError(t, err)
		_, got := tags(t, b)
		for _, v := range got["PWAV"][0][20:] {
			require.NotZero(t, v&0x1f)
		}
	})
	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			ext  string
			in   []byte
			name string
			want string
		}{
			{ext: "TXT", in: saved(t, "DAT"), name: "extension", want: "unknown extension"},
			{ext: "DAT", in: []byte("nothing like it"), name: "other file", want: "not an analysis file"},
			{ext: "DAT", in: saved(t, "DAT")[:900], name: "cut short", want: "overruns"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := anlz.Rewrite(tc.in, tc.ext, audio, nil, nil)
				require.ErrorContains(t, err, tc.want)
			})
		}
	})
}
