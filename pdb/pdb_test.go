package pdb_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/onelib"
	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/pdb"
	cdb "github.com/DEADBA5E/CDB/v2"
)

func tables(n int, title string) onelib.Tables {
	t := onelib.Tables{Tables: map[string]*onelib.Table{
		"artist":           {Rows: []onelib.Row{{"artist_id": int64(1), "name": "Björk"}}},
		"content":          {},
		"image":            {Rows: []onelib.Row{{"image_id": int64(1), "path": "/PIONEER/Artwork/00001/a1.jpg"}}},
		"playlist":         {Rows: []onelib.Row{{"attribute": int64(0), "name": "All", "playlist_id": int64(1), "sequenceNo": int64(0)}}},
		"playlist_content": {},
		"property":         {Rows: []onelib.Row{{"createdDate": "2026-12-25", "deviceName": "USB é"}}},
	}}
	for i := range int64(n) {
		t.Tables["content"].Rows = append(t.Tables["content"].Rows, onelib.Row{
			"analysisDataFilePath": fmt.Sprintf("/PIONEER/USBANLZ/P000/%08X/ANLZ0000.DAT", i), "artist_id_artist": int64(1), "content_id": i + 1,
			"djComment": strings.Repeat("é", 5000), "fileName": "x.mp3", "image_id": int64(1), "path": fmt.Sprintf("/Contents/%d é.mp3", i), "title": title,
		})
		t.Tables["playlist_content"].Rows = append(t.Tables["playlist_content"].Rows, onelib.Row{"content_id": i + 1, "playlist_id": int64(1), "sequenceNo": i + 1})
	}
	return t
}

func rows(t *testing.T, b []byte) map[uint32]int {
	t.Helper()
	const page, dataFlag = 4096, 0x40
	le := binary.LittleEndian
	out := map[uint32]int{}
	for i := range le.Uint32(b[8:]) {
		entry := b[28+16*i:]
		kind, at, last := le.Uint32(entry), le.Uint32(entry[8:]), le.Uint32(entry[12:])
		seen := map[uint32]bool{}
		for {
			require.False(t, seen[at], "table %d loops", kind)
			require.Less(t, int(at), len(b)/page)
			seen[at] = true
			p := b[at*page:][:page]
			require.Equal(t, []uint32{at, kind}, []uint32{le.Uint32(p[4:]), le.Uint32(p[8:])})
			if p[0x1b]&dataFlag == 0 {
				out[kind] += int(le.Uint32(p[0x18:]) >> 13 & 0x7ff)
			}
			if at == last {
				break
			}
			at = le.Uint32(p[12:])
		}
		require.GreaterOrEqual(t, int(le.Uint32(entry[4:])), 1)
	}
	return out
}

// ! live has the rows of a table that aren't deleted, each up to the next row.
func live(t *testing.T, b []byte, table int) (out [][]byte) {
	t.Helper()
	const group, header, page = 0x24, 0x28, 4096
	le := binary.LittleEndian
	span := b[28+16*table:]
	for at, last := le.Uint32(span[8:]), le.Uint32(span[12:]); ; {
		p := b[at*page:][:page]
		if p[0x1b]&0x40 == 0 {
			slots, end := int(le.Uint32(p[0x18:])&0x1fff), int(le.Uint16(p[0x1e:]))
			require.Equal(t, page-header-end-2*slots-4*((slots+15)/16), int(le.Uint16(p[0x1c:])), "free space")
			starts := make([]int, slots+1)
			starts[slots] = end
			for i := range slots {
				starts[i] = int(le.Uint16(p[page-i/16*group-6-2*(i%16):]))
			}
			for i := range slots {
				if le.Uint16(p[page-i/16*group-4:])&(1<<(i%16)) != 0 {
					out = append(out, p[header+starts[i]:header+starts[i+1]])
				}
			}
		}
		if at == last {
			return out
		}
		at = le.Uint32(p[12:])
	}
}

func str(b []byte) string {
	n := int(binary.LittleEndian.Uint16(b[1:]))
	switch {
	case b[0]&1 == 1:
		return string(b[1 : b[0]>>1])
	case b[0] == 0x40:
		return string(b[4:n])
	case b[4] == 3:
		return string(b[5 : n-1])
	}
	var u []uint16
	for i := 4; i < n; i += 2 {
		u = append(u, binary.LittleEndian.Uint16(b[i:]))
	}
	return string(utf16.Decode(u))
}

func trackText(row []byte) []string {
	out := make([]string, 21)
	for i := range out {
		out[i] = str(row[binary.LittleEndian.Uint16(row[0x5e+2*i:]):])
	}
	return out
}

// ! TestRekordbox builds a PDB out of the OneLibrary that rekordbox wrote, and compares it with the PDB that
// ! rekordbox wrote beside it.
func TestRekordbox(t *testing.T) {
	const dir = "../testdata/wired"
	want, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(pdb.Path)))
	require.NoError(t, err)
	in, err := onelib.ReadFile(t.Context(), filepath.Join(dir, onelib.LibraryPath))
	require.NoError(t, err)
	in.Tables["image"].Rows[0]["path"] = "/PIONEER/Artwork/00001/a1.jpg"
	got, err := pdb.Build(in)
	require.NoError(t, err)
	t.Run("tables", func(t *testing.T) {
		const rowNumber, tables, tracks = 2, 20, 0
		for table := range tables {
			w, g := live(t, want, table), live(t, got, table)
			require.Len(t, g, len(w), "table %d", table)
			for i := range w {
				w[i], g[i] = bytes.TrimRight(w[i], "\x00"), bytes.TrimRight(g[i], "\x00")
				if table == tracks {
					w[i], g[i] = w[i][:0x5e], g[i][:0x5e]
				}
				if table == 19 {
					w[i][rowNumber], g[i][rowNumber] = 0, 0
					w[i][9] = 0
				}
				require.Equal(t, w[i], g[i], "row %d of table %d", i, table)
			}
		}
	})
	t.Run("track text", func(t *testing.T) {
		w, g := trackText(live(t, want, 0)[0]), trackText(live(t, got, 0)[0])
		require.Equal(t, []string{"3", "3", "4"}, w[2:5])
		copy(w[2:5], []string{"", "", ""})
		require.Equal(t, w, g)
	})
	t.Run("page chains", func(t *testing.T) {
		const header, page = 0x28, 4096
		spares := map[uint32]bool{}
		require.Equal(t, len(want), len(got))
		for table := range 20 {
			at := 28 + 16*table
			require.Equal(t, want[at+8:at+16], got[at+8:at+16], "table %d", table)
			le := binary.LittleEndian
			first, last, spare := int(le.Uint32(got[at+8:])), int(le.Uint32(got[at+12:])), le.Uint32(got[at+4:])
			end := page
			// ! rekordbox notes in these two that it deleted rows since, which a new PDB never has
			if table == 17 || table == 18 {
				end = header + 3*4
			}
			require.Equal(t, want[first*page+header:first*page+end], got[first*page+header:first*page+end], "index of table %d", table)
			require.Equal(t, spare, le.Uint32(got[last*page+12:]), "table %d", table)
			require.False(t, spares[spare], "table %d shares its next page", table)
			spares[spare] = true
		}
	})
}

func TestBuild(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		for _, tc := range []struct {
			n    int
			name string
		}{{n: 0, name: "none"}, {n: 1, name: "one"}, {n: 700, name: "many"}} {
			t.Run(tc.name, func(t *testing.T) {
				n := tc.n
				b, err := pdb.Build(tables(n, "Jóga"))
				require.NoError(t, err)
				got := rows(t, b)
				require.Equal(t, []int{n, 1, 1, n, 1, 1}, []int{got[0], got[2], got[7], got[8], got[13], got[19]})
				first := int(binary.LittleEndian.Uint32(b[28+16*19+8:]))
				require.Equal(t, uint32(first+1)<<3, binary.LittleEndian.Uint32(b[4096*first+0x3c:]), "the index of the last table points at its own page")
				back, err := pdb.Read(b)
				require.NoError(t, err)
				require.Len(t, back.Tables["content"].Rows, n)
				require.Equal(t, []onelib.Row{{"image_id": int64(1), "path": "/PIONEER/Artwork/00001/a1.jpg"}}, back.Tables["image"].Rows)
				for i, r := range back.Tables["content"].Rows {
					require.Equal(t, onelib.Row{
						"analysisDataFilePath": fmt.Sprintf("/PIONEER/USBANLZ/P000/%08X/ANLZ0000.DAT", i), "content_id": int64(i + 1), "fileName": "x.mp3", "fileSize": int64(0), "path": fmt.Sprintf("/Contents/%d é.mp3", i),
					}, r)
				}
			})
		}
	})
	t.Run("every field", func(t *testing.T) {
		numbers := map[int]string{
			0x08: "samplingRate", 0x0c: "artist_id_composer", 0x10: "fileSize", 0x14: "masterContentId", 0x18: "masterDbId", 0x1c: "image_id", 0x20: "key_id",
			0x24: "artist_id_originalArtist", 0x28: "label_id", 0x2c: "artist_id_remixer", 0x30: "bitrate", 0x34: "trackNo", 0x38: "bpmx100", 0x3c: "genre_id",
			0x40: "album_id", 0x44: "artist_id_artist", 0x48: "content_id",
		}
		small := map[int]string{0x4c: "discNo", 0x4e: "djPlayCount", 0x50: "releaseYear", 0x52: "bitDepth", 0x54: "length"}
		words := map[int]string{0: "isrc", 11: "releaseDate", 12: "subtitle", 14: "analysisDataFilePath", 16: "djComment", 17: "title", 19: "fileName", 20: "path"}
		in := tables(1, "")
		r := in.Tables["content"].Rows[0]
		for at, name := range numbers {
			r[name] = int64(70000 + at)
		}
		for at, name := range small {
			r[name] = int64(700 + at)
		}
		want := make([]string, 21)
		for i, name := range words {
			want[i] = name + " text"
			r[name] = want[i]
		}
		want[6], want[7], want[10], want[15] = "ON", "ON", "2026-12-26", "2026-12-26"
		r["color_id"], r["dateAdded"], r["fileType"], r["isHotCueAutoLoadOn"], r["isKuvoDeliverStatusOn"], r["rating"] = int64(3), "2026-12-26", int64(11), int64(1), int64(1), int64(5)
		b, err := pdb.Build(in)
		require.NoError(t, err)
		got := live(t, b, 0)[0]
		for at, name := range numbers {
			require.Equal(t, uint32(70000+at), binary.LittleEndian.Uint32(got[at:]), name)
		}
		for at, name := range small {
			require.Equal(t, uint16(700+at), binary.LittleEndian.Uint16(got[at:]), name)
		}
		require.Equal(t, []byte{3, 5, 11}, got[0x58:0x5b])
		require.Equal(t, want, trackText(got))
	})
	t.Run("names", func(t *testing.T) {
		const albums, artists, colors, folders, genres, keys, labels = 3, 2, 6, 7, 1, 5, 4
		in := tables(0, "")
		for table, rows := range map[string][]onelib.Row{
			"album":    {{"album_id": int64(70001), "artist_id": int64(70002), "name": "Post"}},
			"artist":   {{"artist_id": int64(70002), "name": "Björk"}},
			"color":    {{"color_id": int64(3), "name": "Orange"}},
			"genre":    {{"genre_id": int64(70003), "name": "House"}},
			"key":      {{"key_id": int64(4), "name": "Am"}},
			"label":    {{"label_id": int64(70005), "name": "One Little Indian"}},
			"playlist": {{"attribute": int64(1), "name": "Folder", "playlist_id": int64(6), "sequenceNo": int64(0)}, {"attribute": int64(0), "name": "Set", "playlist_id": int64(7), "playlist_id_parent": int64(6), "sequenceNo": int64(2)}},
		} {
			in.Tables[table] = &onelib.Table{Rows: rows}
		}
		b, err := pdb.Build(in)
		require.NoError(t, err)
		for _, tc := range []struct {
			ids   []uint32
			name  string
			row   int
			table int
			text  int
		}{
			{ids: []uint32{0x80, 0, 70002, 70001, 0}, name: "Post", table: albums, text: 0x16},
			{ids: []uint32{0x60, 70002}, name: "Björk", table: artists, text: 10},
			{ids: []uint32{0, 3 | 3<<8}, name: "Orange", table: colors, text: 8},
			{ids: []uint32{70003}, name: "House", table: genres, text: 4},
			{ids: []uint32{4, 4}, name: "Am", table: keys, text: 8},
			{ids: []uint32{70005}, name: "One Little Indian", table: labels, text: 4},
			{ids: []uint32{0, 0, 0, 6, 1}, name: "Folder", table: folders, text: 20},
			{ids: []uint32{6, 0, 2, 7, 0}, name: "Set", row: 1, table: folders, text: 20},
		} {
			got := live(t, b, tc.table)[tc.row]
			for i, id := range tc.ids {
				require.Equal(t, id, binary.LittleEndian.Uint32(got[4*i:]), "%s at %d", tc.name, 4*i)
			}
			require.Equal(t, tc.name, str(got[tc.text:]))
		}
	})
	t.Run("histories", func(t *testing.T) {
		in := tables(3, "x")
		in.Tables["history"] = &onelib.Table{Rows: []onelib.Row{{"history_id": int64(1), "name": "HISTORY 001"}, {"history_id": int64(2), "name": "HISTORY 002"}}}
		in.Tables["history_content"] = &onelib.Table{}
		for i := range int64(900) {
			in.Tables["history_content"].Rows = append(in.Tables["history_content"].Rows, onelib.Row{"content_id": i%3 + 1, "history_id": i/600 + 1, "sequenceNo": i%600 + 1})
		}
		b, err := pdb.Build(in)
		require.NoError(t, err)
		back, err := pdb.Read(b)
		require.NoError(t, err)
		for _, name := range []string{"history", "history_content"} {
			require.Equal(t, in.Tables[name].Rows, back.Tables[name].Rows)
		}
	})
	t.Run("no room for a comment", func(t *testing.T) {
		in := tables(1, strings.Repeat("é", 250))
		for _, name := range []string{"fileName", "isrc", "subtitle"} {
			in.Tables["content"].Rows[0][name] = strings.Repeat("é", 250)
		}
		b, err := pdb.Build(in)
		require.NoError(t, err)
		back, err := pdb.Read(b)
		require.NoError(t, err)
		require.Equal(t, "/Contents/0 é.mp3", back.Tables["content"].Rows[0]["path"])
		in.Tables["content"].Rows[0]["path"] = strings.Repeat("é", 1000)
		_, err = pdb.Build(in)
		require.ErrorContains(t, err, "is too long")
	})
	t.Run("path is never shortened", func(t *testing.T) {
		in, long := tables(1, ""), "/"+strings.Repeat("a", 1100)
		in.Tables["content"].Rows[0]["path"] = long
		b, err := pdb.Build(in)
		require.NoError(t, err)
		back, err := pdb.Read(b)
		require.NoError(t, err)
		require.Equal(t, long, back.Tables["content"].Rows[0]["path"])
	})
	t.Run("read back", func(t *testing.T) {
		in := tables(2, "")
		first, second := in.Tables["content"].Rows[0], in.Tables["content"].Rows[1]
		first["isHotCueAutoLoadOn"], first["isKuvoDeliverStatusOn"], first["isrc"] = int64(1), int64(0), "GBAYE9700123"
		second["isHotCueAutoLoadOn"], second["isKuvoDeliverStatusOn"], second["isrc"] = int64(0), int64(1), ""
		b, err := pdb.Build(in)
		require.NoError(t, err)
		back, err := pdb.ReadAll(b)
		require.NoError(t, err)
		for i, want := range in.Tables["content"].Rows {
			for _, name := range []string{"isHotCueAutoLoadOn", "isKuvoDeliverStatusOn", "isrc"} {
				require.Equal(t, want[name], back.Tables["content"].Rows[i][name], name)
			}
		}
	})
	t.Run("long title", func(t *testing.T) {
		b, err := pdb.Build(tables(1, strings.Repeat("🎵", 4000)))
		require.NoError(t, err)
		require.Equal(t, 1, rows(t, b)[0])
	})
	t.Run("tracks share pages", func(t *testing.T) {
		const header, info, minimum, page, total = 0x28, 19, 5, 4096, 300
		in := tables(total, "")
		for i, r := range in.Tables["content"].Rows {
			r["djComment"], r["title"] = strings.Repeat("é", i*37%120), fmt.Sprintf("Track %d", i+1)
		}
		b, err := pdb.Build(in)
		require.NoError(t, err)
		le := binary.LittleEndian
		var pages int
		var titles []string
		for at := page; at < len(b); at += page {
			p := b[at:][:page]
			kind, slots := le.Uint32(p[8:]), int(le.Uint32(p[0x18:])&0x1fff)
			if p[0x1b] != 0x34 {
				continue
			}
			require.Contains(t, []uint32{0, info}, kind)
			require.Equal(t, uint16(1<<slots-2), le.Uint16(p[page-4:]), "only the first row of page %d is deleted", at/page)
			require.Equal(t, slots-1, int(le.Uint32(p[0x18:])>>13&0x7ff))
			if kind != 0 {
				continue
			}
			pages++
			for i := 1; i < slots; i++ {
				row := p[header+int(le.Uint16(p[page-6-2*i:])):]
				require.Equal(t, uint16(i)<<5, le.Uint16(row[2:]), "slot %d of page %d", i, at/page)
				titles = append(titles, trackText(row)[17])
			}
		}
		require.Less(t, pages, total/minimum)
		require.Len(t, titles, total)
		for i, title := range titles {
			require.Equal(t, fmt.Sprintf("Track %d", i+1), title)
		}
	})
}

func TestRead(t *testing.T) {
	t.Run("rejects", func(t *testing.T) {
		good, err := pdb.Build(tables(3, "x"))
		require.NoError(t, err)
		noise := append([]byte(nil), good...)
		for i := 4096; i < len(noise); i++ {
			if i%4096 >= 0x1c {
				noise[i] = 0xfe
			}
		}
		for _, tc := range []struct {
			in   []byte
			name string
		}{{in: nil, name: "empty"}, {in: good[:5000], name: "cut short"}, {in: noise, name: "noise"}} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := pdb.Read(tc.in)
				require.Error(t, err)
			})
		}
	})
}

func TestSource(t *testing.T) {
	const fixture = "../testdata/wired"
	load := func(t *testing.T, src importer.Source) cdb.Library {
		t.Helper()
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		_, report, err := importer.Import(t.Context(), db, src)
		require.NoError(t, err)
		require.Zero(t, report.Damaged)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		return lib
	}
	t.Run("same as the OneLibrary beside it", func(t *testing.T) {
		got, want := load(t, pdb.Source{Root: fixture}), load(t, onelib.Source{Root: fixture})
		require.Equal(t, "DEADCATALOG", *got.Catalogs[1].Name)
		require.Equal(t, pdb.CatalogKind, got.Catalogs[1].Kind)
		require.True(t, strings.HasSuffix(*got.Catalogs[1].SourceUri, pdb.Path))
		plain := func(lib cdb.Library) (any, []string) {
			track, ct := lib.Tracks[0], lib.CatalogTracks[0]
			track.AlbumUuid, track.ArtistUuid, track.Uuid = nil, nil, ""
			ct.CatalogUuid, ct.ObservedAt, ct.TrackUuid, ct.Uuid = "", nil, "", ""
			for i := range lib.Cues {
				lib.Cues[i].AnalysisUuid = ""
			}
			var names []string
			for _, p := range lib.CatalogPlaylists {
				names = append(names, p.Name)
			}
			for _, f := range lib.AnalysisFiles {
				names = append(names, *f.Path+" "+*f.Sha256)
			}
			for _, f := range lib.ArtworkFiles {
				names = append(names, *f.Kind)
			}
			return []any{track, ct, lib.Cues, *lib.Artists[0].Name, *lib.Albums[0].Name, *lib.Analyses[0].Key, len(lib.CatalogPlaylistTracks)}, names
		}
		gotRows, gotNames := plain(got)
		wantRows, wantNames := plain(want)
		require.Equal(t, wantRows, gotRows)
		require.Equal(t, wantNames, gotNames)
	})
	t.Run("damaged", func(t *testing.T) {
		good, err := pdb.Build(tables(700, "x"))
		require.NoError(t, err)
		le := binary.LittleEndian
		broken := append([]byte(nil), good...)
		first := int(le.Uint32(broken[28+8:]))
		second := int(le.Uint32(broken[4096*first+12:]))
		le.PutUint32(broken[4096*second+12:], 0xffff)
		part, err := pdb.ReadAll(broken)
		require.NoError(t, err)
		require.Less(t, len(part.Tables["content"].Rows), 700, "players show what is left")
		root := t.TempDir()
		file := filepath.Join(root, filepath.FromSlash(pdb.Path))
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		require.NoError(t, os.WriteFile(file, broken, 0o644))
		_, _, err = pdb.Source{Root: root}.Read(t.Context())
		require.ErrorContains(t, err, "has no page")
		require.NoError(t, os.WriteFile(file, good, 0o644))
		lib, _, err := pdb.Source{Root: root}.Read(t.Context())
		require.NoError(t, err)
		require.Len(t, lib.Tracks, 700)
		row := bytes.LastIndex(good, []byte("/\x00C\x00o\x00n\x00t\x00e\x00n\x00t\x00s\x00"))
		require.Positive(t, row)
		le.PutUint16(good[row-3:], 0xffff)
		require.NoError(t, os.WriteFile(file, good, 0o644))
		lib, report, err := pdb.Source{Root: root}.Read(t.Context())
		require.NoError(t, err)
		require.Equal(t, 1, report.Damaged)
		require.Nil(t, lib.Tracks[699].FilePath)
		require.NotNil(t, lib.Tracks[698].FilePath)
	})
	t.Run("no database", func(t *testing.T) {
		_, _, err := pdb.Source{Root: t.TempDir()}.Read(t.Context())
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}

func TestRetag(t *testing.T) {
	t.Run("follows tracks", func(t *testing.T) {
		const page = 4096
		le := binary.LittleEndian
		ext := cdbtest.Tags(1, 2, 3)
		out, err := pdb.Retag(ext, map[int64]int64{1: 9, 3: 1})
		require.NoError(t, err)
		got := out[2*page:]
		require.Equal(t, uint32(0x24<<24|2<<13|3), le.Uint32(got[0x18:]))
		require.Equal(t, uint16(0b101), le.Uint16(got[page-4:]))
		require.Equal(t, []uint32{9, 2, 1}, []uint32{le.Uint32(got[0x2c:]), le.Uint32(got[0x3c:]), le.Uint32(got[0x4c:])})
		require.Equal(t, uint32(1), le.Uint32(ext[2*page+0x2c:]))
	})
	t.Run("rejects other files", func(t *testing.T) {
		_, err := pdb.Retag([]byte("mine"), nil)
		require.Error(t, err)
	})
}
