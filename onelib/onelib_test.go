package onelib_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/stretchr/testify/require"
)

const fixture = "../testdata/wired"

var update = flag.Bool("update", false, "rewrite golden files")

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

var dropped = map[string][]string{
	"content": {"analysedBits", "analysisDataUpdateCount", "artist_id_lyricist", "contentLink", "cueUpdateCount", "informationUpdateCount", "masterDbId"},
}

var droppedTables = []string{"history", "history_content", "hotCueBankList", "hotCueBankList_cue", "myTag", "myTag_content", "property", "recommendedLike"}

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "lib.cdb"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func export(t *testing.T, db *sql.DB, catalog string) (string, onelib.Tables) {
	t.Helper()
	out := t.TempDir()
	require.NoError(t, onelib.Export(t.Context(), db, catalog, out))
	tables, err := onelib.ReadFile(t.Context(), filepath.Join(out, onelib.LibraryPath))
	require.NoError(t, err)
	return out, tables
}

func imported(t *testing.T, db *sql.DB) cdb.Library {
	t.Helper()
	lib, err := cdb.Load(t.Context(), db)
	require.NoError(t, err)
	lib.Catalogs = slices.DeleteFunc(lib.Catalogs, func(c cdb.Catalog) bool { return c.Kind == "main" })
	return lib
}

func normalized(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	ids := map[string]string{}
	return string(uuidPattern.ReplaceAllFunc(append(raw, '\n'), func(u []byte) []byte {
		if _, ok := ids[string(u)]; !ok {
			ids[string(u)] = fmt.Sprintf("uuid-%d", len(ids)+1)
		}
		return []byte(ids[string(u)])
	}))
}

func TestCipher(t *testing.T) {
	t.Run("encrypt", func(t *testing.T) {
		tests := []struct {
			change func([]byte)
			name   string
			ok     bool
		}{
			{change: func([]byte) {}, name: "round trip", ok: true},
			{change: func(b []byte) { b[5000] ^= 1 }, name: "tampered"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				enc, err := os.ReadFile(filepath.Join(fixture, onelib.LibraryPath))
				require.NoError(t, err)
				plain, err := onelib.Decrypt(enc)
				require.NoError(t, err)
				again, err := onelib.Encrypt(plain)
				require.NoError(t, err)
				require.NotEqual(t, enc, again)
				tc.change(again)
				got, err := onelib.Decrypt(again)
				if !tc.ok {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				require.Equal(t, plain, got)
			})
		}
	})
}

func TestWired(t *testing.T) {
	db := open(t)
	catalog, err := onelib.Import(t.Context(), db, fixture)
	require.NoError(t, err)
	first := imported(t, db)
	out, got := export(t, db, catalog.Uuid)

	t.Run("golden", func(t *testing.T) {
		lib := first
		lib.AnalysisFiles, lib.ArtworkFiles = slices.Clone(first.AnalysisFiles), slices.Clone(first.ArtworkFiles)
		for i := range lib.AnalysisFiles {
			lib.AnalysisFiles[i].Data = nil
		}
		for i := range lib.ArtworkFiles {
			lib.ArtworkFiles[i].Data = nil
		}
		golden := normalized(t, lib)
		path := "../testdata/wired.golden.json"
		if *update {
			require.NoError(t, os.WriteFile(path, []byte(golden), 0o644))
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, string(want), golden, "rerun with -update and review the diff")
	})

	t.Run("reference", func(t *testing.T) {
		want, err := onelib.ReadFile(t.Context(), filepath.Join(fixture, onelib.LibraryPath))
		require.NoError(t, err)
		require.Equal(t, want.Schema, got.Schema)
		for name, w := range want.Tables {
			g := got.Tables[name]
			require.NotNil(t, g, name)
			if slices.Contains(droppedTables, name) {
				continue
			}
			require.Len(t, g.Rows, len(w.Rows), name)
			for i := range w.Rows {
				wr, gr := onelib.Row{}, onelib.Row{}
				for c, v := range w.Rows[i] {
					if !slices.Contains(dropped[name], c) {
						wr[c], gr[c] = v, g.Rows[i][c]
					}
				}
				require.Equal(t, wr, gr, "%s row %d", name, i)
			}
		}
	})

	t.Run("files", func(t *testing.T) {
		tests := []struct {
			name string
			path string
		}{
			{name: "artwork", path: "PIONEER/Artwork/00001/b1.jpg"},
			{name: "artwork thumbnail", path: "PIONEER/Artwork/00001/b1_m.jpg"},
			{name: "anlz 2ex", path: "PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.2EX"},
			{name: "anlz dat", path: "PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.DAT"},
			{name: "anlz ext", path: "PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.EXT"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				w, err := os.ReadFile(filepath.Join(fixture, tc.path))
				require.NoError(t, err)
				g, err := os.ReadFile(filepath.Join(out, tc.path))
				require.NoError(t, err)
				require.True(t, bytes.Equal(w, g))
			})
		}
	})

	t.Run("stable", func(t *testing.T) {
		again := open(t)
		_, err := onelib.Import(t.Context(), again, out)
		require.NoError(t, err)
		require.True(t, normalized(t, first) == normalized(t, imported(t, again)), "a second import differs from the first")
	})
}

func TestImport(t *testing.T) {
	t.Run("version 1 library", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		_, err = onelib.Import(t.Context(), db, filepath.Join(t.TempDir(), "gone"))
		require.ErrorContains(t, err, "cdb schema 1 is read-only")
	})
}

func TestCovers(t *testing.T) {
	picture := func(side int) []byte {
		var b bytes.Buffer
		require.NoError(t, jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, side, side)), nil))
		return b.Bytes()
	}
	lib := cdb.Library{}
	add := func(data []byte, path *string) {
		track := cdb.NewUUID()
		lib.Tracks = append(lib.Tracks, cdb.Track{Title: ptr("T"), Uuid: track})
		lib.ArtworkFiles = append(lib.ArtworkFiles, cdb.ArtworkFile{Data: data, Path: path, TrackUuid: track})
	}
	add(picture(240), nil)
	add(picture(240), nil)
	add([]byte("not a picture"), nil)
	add([]byte("device"), ptr("PIONEER/Artwork/00001/b1.jpg"))
	src := open(t)
	require.NoError(t, cdb.Save(t.Context(), src, lib))
	out, _ := export(t, src, "")
	t.Run("sizes", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			side int
		}{{name: "b2.jpg", side: 80}, {name: "b2_m.jpg", side: 240}} {
			t.Run(tc.name, func(t *testing.T) {
				f, err := os.Open(filepath.Join(out, "PIONEER/Artwork/00001", tc.name))
				require.NoError(t, err)
				defer f.Close()
				cfg, err := jpeg.DecodeConfig(f)
				require.NoError(t, err)
				require.Equal(t, []int{tc.side, tc.side}, []int{cfg.Width, cfg.Height})
			})
		}
	})
	t.Run("files", func(t *testing.T) {
		files, err := os.ReadDir(filepath.Join(out, "PIONEER/Artwork/00001"))
		require.NoError(t, err)
		require.Len(t, files, 3)
	})
	t.Run("tracks", func(t *testing.T) {
		dst := open(t)
		_, err := onelib.Import(t.Context(), dst, out)
		require.NoError(t, err)
		require.Len(t, imported(t, dst).ArtworkFiles, 5)
	})
}

func TestNative(t *testing.T) {
	artist, album, track, analysis, catalog := cdb.NewUUID(), cdb.NewUUID(), cdb.NewUUID(), cdb.NewUUID(), cdb.NewUUID()
	folder, playlist, observation := cdb.NewUUID(), cdb.NewUUID(), cdb.NewUUID()
	added := cdb.NewTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	lib := cdb.Library{
		Albums:   []cdb.Album{{ArtistUuid: &artist, Name: ptr("Album"), Uuid: album}},
		Analyses: []cdb.Analysis{{Bpm100: ptr[int64](12800), Key: ptr("2A"), Provider: ptr(onelib.Provider), Selected: 1, TrackUuid: track, Uuid: analysis}},
		AnalysisFiles: []cdb.AnalysisFile{
			{AnalysisUuid: analysis, Kind: "DAT", Path: ptr("PIONEER/USBANLZ/P001/ANLZ0000.DAT")},
			{AnalysisUuid: analysis, Data: []byte{}, Kind: "EXT", Path: ptr("PIONEER/USBANLZ/P001/ANLZ0000.EXT")},
		},
		Artists: []cdb.Artist{{Name: ptr("Artist"), Uuid: artist}},
		CatalogPlaylistTracks: []cdb.CatalogPlaylistTrack{
			{CatalogTrackUuid: observation, CatalogUuid: catalog, PlaylistUuid: playlist, Position: 1},
		},
		CatalogPlaylists: []cdb.CatalogPlaylist{
			{CatalogUuid: catalog, Kind: "folder", Name: "Sets", Uuid: folder},
			{CatalogUuid: catalog, Kind: "playlist", Name: "Peak", ParentUuid: &folder, Uuid: playlist},
		},
		CatalogTracks: []cdb.CatalogTrack{{CatalogUuid: catalog, Provider: onelib.Provider, TrackUuid: track, Uuid: observation}},
		Catalogs:      []cdb.Catalog{{Kind: onelib.CatalogKind, Name: ptr("USB"), Uuid: catalog}},
		Cues: []cdb.Cue{
			{AnalysisUuid: analysis, CueIndex: 0, Kind: ptr(onelib.CueMemory), Source: ptr(onelib.Provider), TimeMs: ptr[int64](1500)},
			{AnalysisUuid: analysis, ColorCode: ptr[int64](3), Comment: ptr("drop"), CueIndex: 1, HotCue: ptr[int64](1), Kind: ptr(onelib.CueHot), Source: ptr(onelib.Provider), TimeMs: ptr[int64](60000)},
			{AnalysisUuid: analysis, CueIndex: 2, HotCue: ptr[int64](5), Kind: ptr(onelib.CueHot), LoopDenominator: ptr[int64](1), LoopNumerator: ptr[int64](4), LoopTimeMs: ptr[int64](67500), Source: ptr(onelib.Provider), TimeMs: ptr[int64](60000)},
		},
		Tracks: []cdb.Track{{
			AddedAt: &added, AlbumUuid: &album, ArtistUuid: &artist, Bpm100: ptr[int64](12800), FileName: ptr("b.flac"), FilePath: ptr("Contents/a/b.flac"),
			Genre: ptr("Techno"), Key: ptr("2A"), RecordLabel: ptr("Label"), Title: ptr("Title"), Uuid: track, Year: ptr[int64](2026),
		}},
	}
	src := open(t)
	require.NoError(t, cdb.Save(t.Context(), src, lib))
	out, _ := export(t, src, catalog)
	dst := open(t)
	_, err := onelib.Import(t.Context(), dst, out)
	require.NoError(t, err)
	got := imported(t, dst)

	t.Run("files", func(t *testing.T) {
		tests := []struct {
			name string
			path string
		}{
			{name: "null data", path: "PIONEER/USBANLZ/P001/ANLZ0000.DAT"},
			{name: "empty data", path: "PIONEER/USBANLZ/P001/ANLZ0000.EXT"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := os.Stat(filepath.Join(out, tc.path))
				require.ErrorIs(t, err, os.ErrNotExist)
			})
		}
	})

	t.Run("tables", func(t *testing.T) {
		tests := []struct {
			got  any
			name string
			want any
		}{
			{got: got.Albums, name: "albums", want: lib.Albums},
			{got: got.Analyses, name: "analyses", want: lib.Analyses},
			{got: got.Artists, name: "artists", want: lib.Artists},
			{got: got.CatalogPlaylistTracks, name: "playlist tracks", want: lib.CatalogPlaylistTracks},
			{got: got.CatalogPlaylists, name: "playlists", want: lib.CatalogPlaylists},
			{got: got.Cues, name: "cues", want: lib.Cues},
			{got: got.Tracks, name: "tracks", want: lib.Tracks},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, normalized(t, tc.want), normalized(t, tc.got))
			})
		}
	})
}

func TestTotals(t *testing.T) {
	track, catalog, observation := cdb.NewUUID(), cdb.NewUUID(), cdb.NewUUID()
	lib := cdb.Library{
		CatalogTracks: []cdb.CatalogTrack{{
			CatalogUuid: catalog, DiscCount: ptr[int64](2), DiscNumber: ptr[int64](1), Provider: onelib.Provider,
			TrackCount: ptr[int64](12), TrackNumber: ptr[int64](3), TrackUuid: track, Uuid: observation,
		}},
		Catalogs: []cdb.Catalog{{Kind: onelib.CatalogKind, Name: ptr("USB"), Uuid: catalog}},
		Tracks: []cdb.Track{{
			DiscCount: ptr[int64](2), DiscNumber: ptr[int64](1), FileName: ptr("b.flac"), FilePath: ptr("Contents/a/b.flac"),
			Title: ptr("Title"), TrackCount: ptr[int64](12), TrackNumber: ptr[int64](3), Uuid: track,
		}},
	}
	without := lib
	without.CatalogTracks, without.Tracks = slices.Clone(lib.CatalogTracks), slices.Clone(lib.Tracks)
	without.CatalogTracks[0].DiscCount, without.CatalogTracks[0].TrackCount = nil, nil
	without.Tracks[0].DiscCount, without.Tracks[0].TrackCount = nil, nil

	t.Run("export", func(t *testing.T) {
		got, _, err := onelib.FromCDB(lib, catalog)
		require.NoError(t, err)
		want, _, err := onelib.FromCDB(without, catalog)
		require.NoError(t, err)
		require.Equal(t, want, got)
		row := got.Tables["content"].Rows[0]
		require.Equal(t, []any{int64(3), int64(1)}, []any{row["trackNo"], row["discNo"]})
	})

	t.Run("import", func(t *testing.T) {
		src := open(t)
		require.NoError(t, cdb.Save(t.Context(), src, lib))
		out, _ := export(t, src, catalog)
		dst := open(t)
		_, err := onelib.Import(t.Context(), dst, out)
		require.NoError(t, err)
		got := imported(t, dst)
		require.Equal(t, normalized(t, without.Tracks), normalized(t, got.Tracks))
		ct := got.CatalogTracks[0]
		require.Equal(t, []any{int64(3), int64(1), (*int64)(nil), (*int64)(nil)}, []any{*ct.TrackNumber, *ct.DiscNumber, ct.TrackCount, ct.DiscCount})
	})
}

func ptr[T any](v T) *T {
	return &v
}

func TestCueNumbers(t *testing.T) {
	t.Run("export", func(t *testing.T) {
		for _, tc := range []struct {
			hotCue int64
			name   string
			want   int64
		}{
			{hotCue: 3, name: "C", want: 3},
			{hotCue: 4, name: "D as a slot", want: 5},
			{hotCue: 9, name: "H", want: 9},
			{hotCue: 12, name: "unknown", want: 12},
		} {
			t.Run(tc.name, func(t *testing.T) {
				lib := cdb.Library{
					Analyses:      []cdb.Analysis{{Selected: 1, TrackUuid: "track", Uuid: "analysis"}},
					CatalogTracks: []cdb.CatalogTrack{{CatalogUuid: "usb", TrackUuid: "track", Uuid: "row"}},
					Catalogs:      []cdb.Catalog{{Kind: onelib.CatalogKind, Uuid: "usb"}},
					Cues:          []cdb.Cue{{AnalysisUuid: "analysis", HotCue: &tc.hotCue, TimeMs: new(int64(1))}},
					Tracks:        []cdb.Track{{FilePath: new("a.mp3"), Uuid: "track"}},
				}
				tables, _, err := onelib.FromCDB(lib, "usb")
				require.NoError(t, err)
				require.Equal(t, tc.want, tables.Tables["cue"].Rows[0]["kind"])
			})
		}
	})
}
