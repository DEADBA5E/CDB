package onelib_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/DEADBA5E/CDB/onelib"
	v1 "github.com/DEADBA5E/CDB/v1"
	cdb "github.com/DEADBA5E/CDB/v2"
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

// ! imported is the library without what differs between two imports of the same drive.
func imported(t *testing.T, db *sql.DB) cdb.Library {
	t.Helper()
	lib, err := cdb.Load(t.Context(), db)
	require.NoError(t, err)
	lib.Catalogs = slices.DeleteFunc(lib.Catalogs, func(c cdb.Catalog) bool { return c.Kind == "main" })
	for i := range lib.Catalogs {
		c := &lib.Catalogs[i]
		c.CreatedAt, c.SourceUri, c.UpdatedAt = nil, nil, nil
	}
	for i := range lib.CatalogTracks {
		lib.CatalogTracks[i].FileUri, lib.CatalogTracks[i].ObservedAt = nil, nil
	}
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
	catalog, _, err := importer.Import(t.Context(), db, onelib.Source{Root: fixture})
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
		_, _, err := importer.Import(t.Context(), again, onelib.Source{Root: out})
		require.NoError(t, err)
		require.True(t, normalized(t, first) == normalized(t, imported(t, again)), "a second import differs from the first")
	})
}

func TestImport(t *testing.T) {
	t.Run("catalog", func(t *testing.T) {
		db := open(t)
		catalog, report, err := importer.Import(t.Context(), db, onelib.Source{Root: fixture})
		require.NoError(t, err)
		require.Len(t, report.Skipped, 1)
		require.Equal(t, "1 My Tag of a track", report.Skipped[0].String())
		require.Equal(t, onelib.CatalogKind, catalog.Kind)
		require.Equal(t, "DEADCATALOG", *catalog.Name)
		require.True(t, strings.HasSuffix(*catalog.SourceUri, "/testdata/wired/"+onelib.LibraryPath), *catalog.SourceUri)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.NotNil(t, lib.CatalogTracks[0].ObservedAt)
		require.True(t, strings.HasSuffix(*lib.CatalogTracks[0].FileUri, "/testdata/wired/Contents/Various%20Artists/The%20WIRED%20CD%20_%20Rip.%20Sample.%20Mash.%20Share_/12.mp3"), *lib.CatalogTracks[0].FileUri)
		_, _, err = importer.Import(t.Context(), db, onelib.Source{Root: fixture})
		require.ErrorIs(t, err, importer.ErrImported)
	})
	t.Run("version 1 library", func(t *testing.T) {
		db, err := v1.Open(t.Context(), v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		_, _, err = importer.Import(t.Context(), db, onelib.Source{Root: filepath.Join(t.TempDir(), "gone")})
		require.ErrorContains(t, err, "cdb version 1 is read-only")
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
		_, _, err := importer.Import(t.Context(), dst, onelib.Source{Root: out})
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
	_, _, err := importer.Import(t.Context(), dst, onelib.Source{Root: out})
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

func TestDamaged(t *testing.T) {
	n := func(v int64) any { return v }
	track := func(id int64, title string) onelib.Row {
		return onelib.Row{"content_id": n(id), "path": "/Contents/" + title + ".mp3", "title": title}
	}
	list := func(id, parent, attribute int64, name string) onelib.Row {
		return onelib.Row{"attribute": n(attribute), "name": name, "playlist_id": n(id), "playlist_id_parent": n(parent), "sequenceNo": n(id)}
	}
	entry := func(list, track, at int64) onelib.Row {
		return onelib.Row{"content_id": n(track), "playlist_id": n(list), "sequenceNo": n(at)}
	}
	two := track(2, "Two")
	two["rating"] = n(80)
	tables := onelib.Tables{Tables: map[string]*onelib.Table{
		"content": {Rows: []onelib.Row{track(1, "One"), two, track(2, "Two again")}},
		"cue": {Rows: []onelib.Row{
			{"content_id": n(1), "cue_id": n(1), "inUsec": n(0)},
			{"content_id": n(1), "cue_id": n(2)},
			{"content_id": n(9), "cue_id": n(3), "inUsec": n(1000)},
		}},
		"history": {Rows: []onelib.Row{{"history_id": n(1), "name": "HISTORY 001"}}},
		"playlist": {Rows: []onelib.Row{
			list(1, 2, 0, "Child first"), list(2, 0, 1, "Folder"), list(3, 4, 1, "Loop A"), list(4, 3, 1, "Loop B"),
			list(5, 99, 0, "Orphan"), list(6, 1, 0, "In a playlist"), list(6, 0, 0, "Again"),
		}},
		"playlist_content": {Rows: []onelib.Row{entry(1, 2, 7), entry(1, 1, 3), entry(1, 9, 4), entry(1, 1, 7), entry(2, 1, 1), entry(77, 1, 1)}},
	}}
	lib, report, err := onelib.ToCDB(t.Context(), tables, nil)
	require.NoError(t, err)
	require.NoError(t, cdb.Save(t.Context(), open(t), lib))
	t.Run("playlists", func(t *testing.T) {
		names, parents := map[string]string{}, map[string]string{}
		for _, p := range lib.CatalogPlaylists {
			names[p.Uuid] = p.Name
			parents[p.Name] = ""
			if p.ParentUuid != nil {
				parents[p.Name] = names[*p.ParentUuid]
			}
		}
		require.Equal(t, map[string]string{"Child first": "Folder", "Folder": "", "In a playlist": "", "Loop A": "", "Loop B": "Loop A", "Orphan": ""}, parents)
	})
	t.Run("entries", func(t *testing.T) {
		var got []string
		for _, e := range lib.CatalogPlaylistTracks {
			i := slices.IndexFunc(lib.CatalogTracks, func(ct cdb.CatalogTrack) bool { return ct.Uuid == e.CatalogTrackUuid })
			got = append(got, fmt.Sprintf("%d %s", e.Position, *lib.CatalogTracks[i].Title))
		}
		require.Equal(t, []string{"1 One", "2 Two", "3 One"}, got)
	})
	t.Run("cues", func(t *testing.T) {
		require.Len(t, lib.Cues, 1)
		require.Zero(t, *lib.Cues[0].TimeMs)
	})
	t.Run("report", func(t *testing.T) {
		var got []string
		for _, g := range report.Skipped {
			got = append(got, g.String())
		}
		require.Equal(t, []string{"1 duplicate", "1 cue with no position", "1 cue of no track", "1 repeated playlist", "3 playlist entries", "1 play history"}, got)
	})
	t.Run("ratings", func(t *testing.T) {
		require.Equal(t, int64(80), *lib.Tracks[1].Rating, "80 of 100, as older exports wrote it")
	})
	t.Run("unknown numbers", func(t *testing.T) {
		require.Nil(t, lib.Tracks[0].Bpm100)
		require.Nil(t, lib.Tracks[0].Rating)
	})
}

type unreadable struct{}

func (unreadable) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Err: syscall.EIO, Op: "open", Path: name}
}

func TestDrivePaths(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "file"), nil, 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(root, "folder.DAT"), 0o755))
	read := func(files fs.FS, path string) (cdb.Library, error) {
		lib, _, err := onelib.ToCDB(t.Context(), onelib.Tables{Tables: map[string]*onelib.Table{
			"content": {Rows: []onelib.Row{{"analysisDataFilePath": path, "content_id": int64(1), "image_id": int64(1), "path": "/a.mp3"}}},
			"image":   {Rows: []onelib.Row{{"image_id": int64(1), "path": path}}},
		}}, files)
		return lib, err
	}
	t.Run("damaged", func(t *testing.T) {
		for _, tc := range []struct{ name, path string }{
			{name: "below a file", path: "/file/ANLZ0000.DAT"},
			{name: "folder", path: "/folder.DAT"},
			{name: "missing", path: "/gone/ANLZ0000.DAT"},
			{name: "null byte", path: "/a\x00b.DAT"},
			{name: "outside the drive", path: "/../ANLZ0000.DAT"},
			{name: "too long", path: "/" + strings.Repeat("a", 5000) + ".DAT"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				lib, err := read(os.DirFS(root), tc.path)
				require.NoError(t, err)
				require.Len(t, lib.Tracks, 1)
				require.Empty(t, lib.AnalysisFiles)
				require.Empty(t, lib.ArtworkFiles)
			})
		}
	})
	t.Run("unreadable drive", func(t *testing.T) {
		_, err := read(unreadable{}, "/ANLZ0000.DAT")
		require.ErrorIs(t, err, syscall.EIO)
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
		_, _, err := importer.Import(t.Context(), dst, onelib.Source{Root: out})
		require.NoError(t, err)
		got := imported(t, dst)
		require.Equal(t, normalized(t, without.Tracks), normalized(t, got.Tracks))
		ct := got.CatalogTracks[0]
		require.Equal(t, []any{int64(3), int64(1), (*int64)(nil), (*int64)(nil)}, []any{*ct.TrackNumber, *ct.DiscNumber, ct.TrackCount, ct.DiscCount})
	})
}
