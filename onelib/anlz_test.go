package onelib_test

import (
	"bytes"
	"encoding/binary"
	"testing"
	"testing/fstest"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/onelib"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

const (
	loop   = 2
	noLoop = 0xffffffff
	point  = 1
)

func section(name string, header int, parts ...[]byte) []byte {
	b := make([]byte, header)
	copy(b, name)
	b = append(b, bytes.Join(parts, nil)...)
	binary.BigEndian.PutUint32(b[4:], uint32(header))
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

func extended(slot uint32, kind byte, time, end uint32, comment string, color ...byte) []byte {
	b := make([]byte, 0x2c)
	copy(b, "PCP2")
	binary.BigEndian.PutUint32(b[0x0c:], slot)
	b[0x10] = kind
	binary.BigEndian.PutUint32(b[0x14:], time)
	binary.BigEndian.PutUint32(b[0x18:], end)
	if kind == loop {
		b[0x1c], b[0x25], b[0x27] = 3, 4, 1
	}
	if comment != "" {
		for _, u := range append(utf16.Encode([]rune(comment)), 0) {
			b = binary.BigEndian.AppendUint16(b, u)
		}
		binary.BigEndian.PutUint32(b[0x28:], uint32(len(b)-0x2c))
	}
	b = append(b, color...)
	binary.BigEndian.PutUint32(b[4:], 0x10)
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	return b
}

func plain(slot uint32, kind byte, time, end uint32) []byte {
	b := make([]byte, 0x38)
	copy(b, "PCPT")
	binary.BigEndian.PutUint32(b[4:], 0x1c)
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	binary.BigEndian.PutUint32(b[0x0c:], slot)
	b[0x1c] = kind
	binary.BigEndian.PutUint32(b[0x20:], time)
	binary.BigEndian.PutUint32(b[0x24:], end)
	return b
}

func TestCues(t *testing.T) {
	const dat, ext = "PIONEER/USBANLZ/P001/ANLZ0000.DAT", "PIONEER/USBANLZ/P001/ANLZ0000.EXT"
	hot := func(i, slot, ms int64) cdb.Cue {
		return cdb.Cue{CueIndex: i, HotCue: &slot, Kind: ptr(onelib.CueHot), ListType: ptr[int64](1), Source: ptr(onelib.Provider), TimeMs: &ms}
	}
	memory := func(i, ms int64) cdb.Cue {
		return cdb.Cue{CueIndex: i, Kind: ptr(onelib.CueMemory), ListType: ptr[int64](0), Source: ptr(onelib.Provider), TimeMs: &ms}
	}
	with := func(c cdb.Cue, change func(c *cdb.Cue)) cdb.Cue {
		change(&c)
		return c
	}
	looped := with(memory(3, 1000), func(c *cdb.Cue) {
		c.ColorID, c.LoopDenominator, c.LoopNumerator, c.LoopTimeMs = ptr[int64](3), ptr[int64](1), ptr[int64](4), ptr[int64](3000)
	})
	colored := with(hot(1, 6, 5000), func(c *cdb.Cue) {
		c.ColorBlue, c.ColorCode, c.ColorGreen, c.ColorRed, c.Comment = ptr[int64](40), ptr[int64](10), ptr[int64](30), ptr[int64](20), ptr("Drop é")
	})
	full := section("PMAI", 28,
		section("PCOB", 24, plain(1, point, 99, noLoop)),
		section("PCO2", 20, extended(8, point, 8000, noLoop, ""), extended(5, point, 5000, noLoop, "Drop é", 10, 20, 30, 40), extended(3, point, 7000, noLoop, "")),
		section("PCO2", 20, extended(0, loop, 1000, 3000, "")),
	)
	cut := section("PMAI", 28, section("PCOB", 24, plain(1, point, 99, noLoop)), section("PCO2", 20, extended(2, point, 5, noLoop, "")))
	content := onelib.Row{"analysisDataFilePath": "/" + dat, "content_id": int64(1), "path": "/Contents/a.mp3"}
	read := func(t *testing.T, files map[string][]byte, table ...onelib.Row) []cdb.Cue {
		t.Helper()
		disk := fstest.MapFS{}
		for name, b := range files {
			disk[name] = &fstest.MapFile{Data: b}
		}
		lib, _, err := onelib.ToCDB(t.Context(), onelib.Tables{Tables: map[string]*onelib.Table{"content": {Rows: []onelib.Row{content}}, "cue": {Rows: table}}}, disk)
		require.NoError(t, err)
		require.Len(t, lib.Analyses, 1)
		for i := range lib.Cues {
			require.Equal(t, lib.Analyses[0].Uuid, lib.Cues[i].AnalysisUuid)
			lib.Cues[i].AnalysisUuid = ""
		}
		return lib.Cues
	}
	t.Run("read", func(t *testing.T) {
		for _, tc := range []struct {
			files map[string][]byte
			name  string
			want  []cdb.Cue
		}{
			{files: map[string][]byte{ext: full}, name: "all kinds", want: []cdb.Cue{hot(0, 3, 7000), colored, hot(2, 9, 8000), looped}},
			{
				files: map[string][]byte{
					dat: section("PMAI", 28, section("PCOB", 24, plain(1, point, 10, noLoop)), section("PCOB", 24, plain(0, point, 1000, noLoop), plain(0, loop, 1000, 3000))),
					ext: section("PMAI", 28, section("PCOB", 24, plain(4, point, 40, noLoop), plain(1, point, 10, noLoop))),
				},
				name: "only the old sections",
				want: []cdb.Cue{hot(0, 1, 10), hot(1, 5, 40), memory(2, 1000), with(memory(3, 1000), func(c *cdb.Cue) { c.LoopTimeMs = ptr[int64](3000) })},
			},
			{files: map[string][]byte{ext: cut[:len(cut)-1]}, name: "cut short", want: []cdb.Cue{hot(0, 1, 99)}},
			{files: map[string][]byte{ext: []byte("not an analysis file")}, name: "another file"},
			{files: map[string][]byte{ext: []byte("PMAI\xff\xff\xff\xff\xff\xff\xff\xff")}, name: "broken header"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.want, read(t, tc.files))
			})
		}
	})
	t.Run("the cue table goes first", func(t *testing.T) {
		got := read(t, map[string][]byte{ext: full}, onelib.Row{"content_id": int64(1), "cue_id": int64(1), "inUsec": int64(2_000_000), "kind": int64(1)})
		require.Len(t, got, 1)
		require.Equal(t, int64(2000), *got[0].TimeMs)
	})
	t.Run("export", func(t *testing.T) {
		if testing.Short() {
			t.Skip("encrypts ten databases")
		}
		for _, tc := range []struct {
			change string
			first  int64
			name   string
			table  int
		}{
			{change: `SELECT 1`, first: 142, name: "unchanged"},
			{change: `UPDATE cues SET time_ms = 200 WHERE hot_cue = 1`, first: 200, name: "changed", table: 4},
			{change: `DELETE FROM analysis_files WHERE kind = 'DAT'`, first: 142, name: "no DAT file", table: 4},
			{change: `UPDATE analysis_files SET path = NULL WHERE kind = 'EXT'`, first: 142, name: "no path", table: 4},
			{change: `UPDATE analysis_files SET path = 'PIONEER/USBANLZ/P001/ANLZ0000.EXT' WHERE kind = 'EXT'`, first: 142, name: "another folder", table: 4},
			{change: `DELETE FROM cues`, first: 142, name: "all deleted, or imported before cues were"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				db := open(t)
				catalog, _, err := importer.Import(t.Context(), db, onelib.Source{Root: fixture})
				require.NoError(t, err)
				_, err = db.Exec(tc.change)
				require.NoError(t, err)
				out, tables := export(t, db, catalog.Uuid)
				require.Len(t, tables.Tables["cue"].Rows, tc.table)
				again := open(t)
				_, _, err = importer.Import(t.Context(), again, onelib.Source{Root: out})
				require.NoError(t, err)
				cues := imported(t, again).Cues
				require.Len(t, cues, 4)
				require.Equal(t, tc.first, *cues[0].TimeMs)
			})
		}
	})
	t.Run("two tracks with the same files", func(t *testing.T) {
		if testing.Short() {
			t.Skip("encrypts two databases")
		}
		var lib cdb.Library
		for _, ms := range []uint32{100, 200} {
			track, analysis := cdb.NewUUID(), cdb.NewUUID()
			lib.Tracks = append(lib.Tracks, cdb.Track{FilePath: ptr("Contents/a.mp3"), Title: ptr("T"), Uuid: track})
			lib.Analyses = append(lib.Analyses, cdb.Analysis{Provider: ptr(onelib.Provider), Selected: 1, TrackUuid: track, Uuid: analysis})
			lib.AnalysisFiles = append(lib.AnalysisFiles, cdb.AnalysisFile{AnalysisUuid: analysis, Data: section("PMAI", 28, section("PCOB", 24, plain(1, point, ms, noLoop))), Kind: "DAT", Path: ptr(dat)})
			lib.Cues = append(lib.Cues, with(hot(0, 1, int64(ms)), func(c *cdb.Cue) { c.AnalysisUuid = analysis }))
		}
		db := open(t)
		require.NoError(t, cdb.Save(t.Context(), db, lib))
		out, _ := export(t, db, "")
		again := open(t)
		_, _, err := importer.Import(t.Context(), again, onelib.Source{Root: out})
		require.NoError(t, err)
		var times []int64
		for _, c := range imported(t, again).Cues {
			times = append(times, *c.TimeMs)
		}
		require.ElementsMatch(t, []int64{100, 200}, times)
	})
}
