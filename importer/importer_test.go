package importer_test

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/itunes"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
	"github.com/DEADBA5E/CDB/traktor"
	cdb "github.com/DEADBA5E/CDB/v2"
)

func write(t *testing.T, file, data string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(file, []byte(data), 0o644))
	return file
}

func itunesXML(root string) string {
	var b strings.Builder
	str := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "<key>%s</key><string>%s</string>", k, html.EscapeString(v))
		}
	}
	num := func(k string, v int64) { fmt.Fprintf(&b, "<key>%s</key><integer>%d</integer>", k, v) }
	b.WriteString(`<plist version="1.0"><dict>`)
	str("Music Folder", "file://"+root+"/House/")
	b.WriteString("<key>Tracks</key><dict>")
	ids := map[string]int64{}
	for i, t := range cdbtest.SharedTracks() {
		ids[t.Title] = int64(i + 1)
		fmt.Fprintf(&b, "<key>%d</key><dict>", i+1)
		num("Track ID", int64(i+1))
		str("Name", t.Title)
		str("Artist", t.Artist)
		str("Album", t.Album)
		str("Genre", t.Genre)
		str("Comments", t.Comment)
		str("Kind", "WAV audio file")
		str("Track Type", "File")
		str("Location", "file://"+root+"/"+t.File)
		num("BPM", t.BPM100/100)
		num("Rating", t.Rating*20)
		num("Track Number", t.Number)
		num("Year", t.Year)
		b.WriteString("</dict>")
	}
	b.WriteString("</dict><key>Playlists</key><array>")
	for _, p := range cdbtest.SharedPlaylists() {
		b.WriteString("<dict>")
		str("Name", p.Name)
		str("Playlist Persistent ID", p.Name)
		str("Parent Persistent ID", p.Parent)
		if p.Tracks == nil {
			b.WriteString("<key>Folder</key><true/>")
		}
		b.WriteString("<key>Playlist Items</key><array>")
		for _, title := range p.Tracks {
			b.WriteString("<dict>")
			num("Track ID", ids[title])
			b.WriteString("</dict>")
		}
		b.WriteString("</array></dict>")
	}
	b.WriteString("</array></dict></plist>")
	return b.String()
}

func traktorNML(root string) string {
	var b strings.Builder
	esc := html.EscapeString
	keys := map[string]string{}
	b.WriteString(`<NML VERSION="19"><COLLECTION>`)
	for _, t := range cdbtest.SharedTracks() {
		dir, file := filepath.Split(root + "/" + t.File)
		dir = strings.ReplaceAll(dir, "/", "/:")
		keys[t.Title] = "HD" + dir + file
		fmt.Fprintf(&b, `<ENTRY TITLE="%s" ARTIST="%s"><LOCATION DIR="%s" FILE="%s" VOLUME="HD"></LOCATION>`, esc(t.Title), esc(t.Artist), esc(dir), esc(file))
		fmt.Fprintf(&b, `<ALBUM TITLE="%s" TRACK="%d"></ALBUM><INFO GENRE="%s" COMMENT="%s" LABEL="%s" REMIXER="%s" KEY="%s" RANKING="%d"`,
			esc(t.Album), t.Number, esc(t.Genre), esc(t.Comment), esc(t.Label), esc(t.Remixer), esc(t.Key), t.Rating*51)
		if t.Year > 0 {
			fmt.Fprintf(&b, ` RELEASE_DATE="%d/1/1"`, t.Year)
		}
		fmt.Fprintf(&b, `></INFO><TEMPO BPM="%f"></TEMPO>`, float64(t.BPM100)/100)
		for _, c := range t.Cues {
			kind, length := 0, int64(0)
			if c.LoopMs > 0 {
				kind, length = 5, c.LoopMs-c.TimeMs
			}
			fmt.Fprintf(&b, `<CUE_V2 NAME="%s" TYPE="%d" START="%d" LEN="%d" HOTCUE="%d"></CUE_V2>`, esc(cmp.Or(c.Comment, "n.n.")), kind, c.TimeMs, length, c.Slot-1)
		}
		b.WriteString("</ENTRY>")
	}
	b.WriteString(`</COLLECTION><PLAYLISTS><NODE TYPE="FOLDER" NAME="$ROOT"><SUBNODES>`)
	lists := cdbtest.SharedPlaylists()
	var nodes func(parent string)
	nodes = func(parent string) {
		for _, p := range lists {
			switch {
			case p.Parent != parent:
			case p.Tracks == nil:
				fmt.Fprintf(&b, `<NODE TYPE="FOLDER" NAME="%s"><SUBNODES>`, p.Name)
				nodes(p.Name)
				b.WriteString(`</SUBNODES></NODE>`)
			default:
				fmt.Fprintf(&b, `<NODE TYPE="PLAYLIST" NAME="%s"><PLAYLIST>`, p.Name)
				for _, title := range p.Tracks {
					fmt.Fprintf(&b, `<ENTRY><PRIMARYKEY TYPE="TRACK" KEY="%s"></PRIMARYKEY></ENTRY>`, esc(keys[title]))
				}
				b.WriteString(`</PLAYLIST></NODE>`)
			}
		}
	}
	nodes("")
	b.WriteString(`</SUBNODES></NODE></PLAYLISTS></NML>`)
	return b.String()
}

// ! shown is what a player should show of an imported library.
func shown(lib cdb.Library) ([]cdbtest.Track, []cdbtest.Playlist) {
	value := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	number := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	artists, albums, cues := map[string]string{}, map[string]string{}, map[string][]cdb.Cue{}
	for _, a := range lib.Artists {
		artists[a.Uuid] = value(a.Name)
	}
	for _, a := range lib.Albums {
		albums[a.Uuid] = value(a.Name)
	}
	for _, c := range lib.Cues {
		cues[c.AnalysisUuid] = append(cues[c.AnalysisUuid], c)
	}
	titles := map[string]string{}
	var tracks []cdbtest.Track
	for _, t := range lib.Tracks {
		var a cdb.Analysis
		if i := slices.IndexFunc(lib.Analyses, func(a cdb.Analysis) bool { return a.TrackUuid == t.Uuid && a.Selected == 1 }); i >= 0 {
			a = lib.Analyses[i]
		}
		t = t.Analyzed(a)
		key, _ := cdb.KeyName(value(t.Key))
		tracks = append(tracks, cdbtest.Track{
			Album: albums[value(t.AlbumUuid)], Artist: artists[value(t.ArtistUuid)], BPM100: number(t.Bpm100), Color: value(t.Color), Comment: value(t.Comment),
			Cues: cdbtest.Cues(cues[a.Uuid]), File: value(t.FilePath), Genre: value(t.Genre), Key: key, Label: value(t.RecordLabel), Number: number(t.TrackNumber),
			Rating: cdb.Stars(t.Rating), Remixer: artists[value(t.RemixerUuid)], Title: value(t.Title), Year: number(t.Year),
		})
	}
	for _, ct := range lib.CatalogTracks {
		titles[ct.Uuid] = value(ct.Title)
	}
	slices.SortFunc(tracks, func(a, b cdbtest.Track) int { return cmp.Compare(a.Title, b.Title) })
	names := map[string]string{}
	var playlists []cdbtest.Playlist
	for _, p := range lib.CatalogPlaylists {
		names[p.Uuid] = p.Name
		out := cdbtest.Playlist{Name: p.Name, Parent: names[value(p.ParentUuid)]}
		for _, e := range lib.CatalogPlaylistTracks {
			if e.PlaylistUuid == p.Uuid {
				out.Tracks = append(out.Tracks, titles[e.CatalogTrackUuid])
			}
		}
		playlists = append(playlists, out)
	}
	slices.SortFunc(playlists, func(a, b cdbtest.Playlist) int { return cmp.Compare(a.Name, b.Name) })
	return tracks, playlists
}

// ! TestSources imports the same library from each kind of source, and expects the same from all of them but for what a
// ! source has no place for.
func TestSources(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	shared, err := cdbtest.Shared(t.Context(), root)
	require.NoError(t, err)
	defer shared.Close()
	drive := func(t *testing.T, database string) string {
		t.Helper()
		out := t.TempDir()
		require.NoError(t, cdbtest.Drive(t.Context(), shared, root, out, database))
		return out
	}
	t.Run("source", func(t *testing.T) {
		for _, tc := range []struct {
			lacks  func(*cdbtest.Track)
			name   string
			source func(t *testing.T) importer.Source
		}{
			{lacks: func(tr *cdbtest.Track) {
				tr.BPM100 -= tr.BPM100 % 100
				tr.Color, tr.Cues, tr.Key, tr.Label, tr.Remixer = "", nil, "", "", ""
			}, name: "iTunes", source: func(t *testing.T) importer.Source {
				return itunes.Source{File: write(t, filepath.Join(t.TempDir(), "library.xml"), itunesXML(root))}
			}},
			{lacks: func(tr *cdbtest.Track) {
				tr.Color, tr.Cues = "", slices.Clone(tr.Cues)
				for i := range tr.Cues {
					tr.Cues[i].Color = 0
				}
			}, name: "Traktor", source: func(t *testing.T) importer.Source {
				return traktor.Source{File: write(t, filepath.Join(t.TempDir(), "collection.nml"), traktorNML(root)), Options: traktor.Options{Root: root}}
			}},
			{lacks: func(*cdbtest.Track) {}, name: "OneLibrary", source: func(t *testing.T) importer.Source { return onelib.Source{Root: drive(t, onelib.LibraryPath)} }},
			{lacks: func(*cdbtest.Track) {}, name: "PDB", source: func(t *testing.T) importer.Source { return pdb.Source{Root: drive(t, pdb.Path)} }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := tc.source(t)
				db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "main.cdb"))
				require.NoError(t, err)
				defer db.Close()
				catalog, report, err := importer.Import(t.Context(), db, src)
				require.NoError(t, err)
				require.Zero(t, report)
				lib, err := cdb.Load(t.Context(), db)
				require.NoError(t, err)
				want := cdbtest.SharedTracks()
				for i := range want {
					tc.lacks(&want[i])
				}
				tracks, playlists := shown(lib)
				require.Equal(t, want, tracks)
				require.Equal(t, cdbtest.SharedPlaylists(), playlists)
				require.NotNil(t, catalog.CreatedAt)
				require.NotEmpty(t, *catalog.Name)
				require.True(t, strings.HasPrefix(*catalog.SourceUri, "file:///"), *catalog.SourceUri)
				for _, ct := range lib.CatalogTracks {
					require.Equal(t, catalog.Uuid, ct.CatalogUuid)
					require.True(t, strings.HasPrefix(*ct.FileUri, "file:///"), *ct.FileUri)
					i := slices.IndexFunc(lib.Tracks, func(t cdb.Track) bool { return t.Uuid == ct.TrackUuid })
					require.Equal(t, lib.Tracks[i].FilePath, ct.FilePath)
				}
				_, _, err = importer.Import(t.Context(), db, src)
				require.ErrorIs(t, err, importer.ErrImported)
				canceled, cancel := context.WithCancel(t.Context())
				cancel()
				_, _, err = src.Read(canceled)
				require.ErrorIs(t, err, context.Canceled)
				used, err := cdb.OpenMemory(t.Context())
				require.NoError(t, err)
				defer used.Close()
				require.NoError(t, cdb.Save(t.Context(), used, cdb.Library{Tracks: []cdb.Track{{Uuid: cdb.NewUUID()}}}))
				_, _, err = importer.Import(t.Context(), used, src)
				require.ErrorIs(t, err, importer.ErrHasTracks)
			})
		}
	})
}

type refused struct{ importer.Source }

func (refused) Check(cdb.Library) error { return os.ErrInvalid }

type library cdb.Library

func (l library) Read(context.Context) (cdb.Library, importer.Report, error) {
	return cdb.Library(l), importer.Report{}, nil
}

func TestImport(t *testing.T) {
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	defer db.Close()
	t.Run("refused by the source", func(t *testing.T) {
		_, _, err := importer.Import(t.Context(), db, refused{library{Catalogs: []cdb.Catalog{{Kind: "x", Uuid: cdb.NewUUID()}}}})
		require.ErrorIs(t, err, os.ErrInvalid)
	})
	t.Run("no catalog", func(t *testing.T) {
		_, _, err := importer.Import(t.Context(), db, library{})
		require.ErrorContains(t, err, "0 catalogs")
	})
	t.Run("nothing saved", func(t *testing.T) {
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, lib.Catalogs, 1)
	})
}
