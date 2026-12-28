package traktor_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/traktor"
	"github.com/DEADBA5E/CDB/traktor/trmd"
	"github.com/DEADBA5E/CDB/traktor/trmd/trmdtest"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

const fixture = "testdata/collection.nml"

var fixtureFiles = []string{"Music/The Band/Debut/01 Opening & Closing.mp3", "Music/Zoë/AC:DC Covers/Fête.mp3", "Disk/Crates/disk.wav"}

func read(t *testing.T) traktor.Collection {
	t.Helper()
	c, err := traktor.ReadFile(t.Context(), fixture)
	require.NoError(t, err)
	return c
}

func touch(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte("audio"), 0o644))
	}
}

// ! fixtureOptions makes the files of the fixture that exist in a new library folder, and maps the
// ! fixture's paths to them.
func fixtureOptions(t *testing.T) traktor.Options {
	t.Helper()
	root := t.TempDir()
	touch(t, root, fixtureFiles...)
	return traktor.Options{Maps: []traktor.Map{{New: filepath.Join(root, "Music"), Old: "/Users/dj/Music"}, {New: filepath.Join(root, "Disk"), Old: "My Disk"}}, Root: root}
}

func toCDB(t *testing.T, c traktor.Collection, opts traktor.Options) (cdb.Library, traktor.Skipped) {
	t.Helper()
	lib, skipped, err := traktor.ToCDB(t.Context(), c, opts)
	require.NoError(t, err)
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, cdb.Save(t.Context(), db, lib))
	return lib, skipped
}

// ! one imports a collection of the single entry e, whose file exists, and returns its track.
func one(t *testing.T, e traktor.Entry) (cdb.Library, cdb.Track) {
	t.Helper()
	root := t.TempDir()
	touch(t, root, "a.mp3")
	e.Location = traktor.Location{Dir: "/:", File: "a.mp3", Volume: "HD"}
	lib, _ := toCDB(t, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
	require.Len(t, lib.Tracks, 1)
	return lib, lib.Tracks[0]
}

func TestRead(t *testing.T) {
	c := read(t)
	t.Run("header", func(t *testing.T) {
		abs, err := filepath.Abs(fixture)
		require.NoError(t, err)
		require.Equal(t, abs, c.Path)
		require.Equal(t, "19", c.Version)
		require.False(t, c.Modified.IsZero())
		require.Len(t, c.Entries, 7)
	})
	t.Run("entry fields", func(t *testing.T) {
		e := c.Entries[0]
		require.Len(t, e.Cues, 7)
		e.Cues = nil
		require.Equal(t, traktor.Entry{
			Album:       "Debut",
			Artist:      "The Band",
			BPM:         120,
			Bitrate:     320000,
			Comment:     "Warm up",
			Genre:       "Darkwave",
			ImportDate:  time.Date(2016, 8, 9, 0, 0, 0, 0, time.UTC),
			Key:         "1m",
			Label:       "Mute",
			LastPlayed:  time.Date(2018, 4, 27, 0, 0, 0, 0, time.UTC),
			Location:    traktor.Location{Dir: "/:Users/:dj/:Music/:The Band/:Debut/:", File: "01 Opening & Closing.mp3", Volume: "Macintosh HD"},
			Modified:    time.Date(2016, 8, 14, 0, 0, 0, 0, time.UTC),
			MusicalKey:  new(int64(21)),
			PlayCount:   11,
			Playtime:    3.6,
			Ranking:     204,
			ReleaseDate: time.Date(1993, 4, 12, 0, 0, 0, 0, time.UTC),
			Remixer:     "Jane Doe",
			Title:       "Opening & Closing",
			TrackCount:  9,
			TrackNumber: 1,
		}, e)
	})
	t.Run("cues", func(t *testing.T) {
		require.Equal(t, []traktor.Cue{
			{HotCue: 0, Name: "AutoGrid", Start: 750, Type: traktor.CueTypeGrid},
			{HotCue: 1, Name: "n.n.", Start: 1000.4, Type: traktor.CueTypeCue},
			{HotCue: -1, Name: "Drop", Start: 1500, Type: traktor.CueTypeCue},
			{HotCue: -1, Name: "n.n.", Start: 100, Type: traktor.CueTypeFadeIn},
			{HotCue: 3, Name: "n.n.", Start: 3000, Type: traktor.CueTypeFadeOut},
			{HotCue: 2, Name: "n.n.", Start: 500, Type: traktor.CueTypeLoad},
			{HotCue: 7, Len: 500.5, Name: "Roll", Start: 2000, Type: traktor.CueTypeLoop},
		}, c.Entries[0].Cues)
	})
	t.Run("playlists", func(t *testing.T) {
		var names []string
		for _, n := range c.Playlists {
			names = append(names, n.Name)
		}
		require.Equal(t, []string{"Sets", "Empty", "Preparation", "_LOOPS", "_RECORDINGS"}, names, "Traktor's own _LOOPS and _RECORDINGS are kept like any playlist")
		sets := c.Playlists[0]
		require.Equal(t, traktor.NodeFolder, sets.Kind)
		require.Len(t, sets.Children, 3)
		require.Equal(t, traktor.NodeSmartlist, sets.Children[2].Kind)
		friday := sets.Children[0]
		require.Equal(t, traktor.NodePlaylist, friday.Kind)
		require.Equal(t, "Macintosh HD/:Users/:dj/:Music/:Zoë/:AC/DC Covers/:Fête.mp3", friday.Keys[0])
		require.Len(t, friday.Keys, 5)
		require.Empty(t, c.Playlists[1].Keys)
	})
	t.Run("coerced values", func(t *testing.T) {
		doc := "<NML VERSION=\"19\"><COLLECTION><ENTRY TITLE=\"a\x01b\" ARTIST=\"c&#1;d\" MODIFIED_DATE=\"never\"><LOCATION DIR=\"/:\" FILE=\"a.mp3\" VOLUME=\"HD\"></LOCATION>" +
			"<INFO COMMENT=\"e\xfff\" PLAYCOUNT=\"many\" PLAYTIME_FLOAT=\"NaN\" IMPORT_DATE=\"yesterday\" RANKING=\"\"></INFO><TEMPO BPM=\"+Inf\"></TEMPO><MUSICAL_KEY VALUE=\"x\"></MUSICAL_KEY>" +
			"<CUE_V2 TYPE=\"0\" START=\"1e999\" HOTCUE=\"one\"></CUE_V2></ENTRY></COLLECTION></NML>"
		c, err := traktor.Read(t.Context(), strings.NewReader(doc))
		require.NoError(t, err)
		require.Equal(t, 11, c.Coerced)
		e := c.Entries[0]
		require.Zero(t, e.Modified)
		require.Equal(t, "a\uFFFDb", e.Title)
		require.Equal(t, "c\uFFFDd", e.Artist)
		require.Equal(t, "e\uFFFDf", e.Comment)
		require.Nil(t, e.MusicalKey)
		require.Zero(t, e.PlayCount)
		require.Zero(t, e.Playtime)
		require.Zero(t, e.BPM)
		require.True(t, e.ImportDate.IsZero())
		require.Len(t, e.Cues, 1)
		require.Equal(t, int64(-1), e.Cues[0].HotCue)
		require.True(t, math.IsNaN(e.Cues[0].Start))
		_, track := one(t, e)
		require.Equal(t, "a\uFFFDb", *track.Title)
	})
	t.Run("not a collection", func(t *testing.T) {
		for _, doc := range []string{"", "<plist><dict/></plist>", "<NML><COLLECTION>"} {
			_, err := traktor.Read(t.Context(), strings.NewReader(doc))
			require.Error(t, err, doc)
		}
		c, err := traktor.Read(t.Context(), strings.NewReader(`<NML VERSION="19"></NML>`))
		require.NoError(t, err)
		require.Empty(t, c.Entries)
	})
}

func TestLocation(t *testing.T) {
	t.Run("paths", func(t *testing.T) {
		for _, tc := range []struct {
			loc  traktor.Location
			name string
			path string
		}{
			{loc: traktor.Location{Dir: "/:Users/:dj/:", File: "a.mp3", Volume: "Macintosh HD"}, name: "boot volume", path: "/Users/dj/a.mp3"},
			{loc: traktor.Location{Dir: "/:", File: "a.mp3", Volume: "My Disk"}, name: "volume root", path: "/a.mp3"},
			{loc: traktor.Location{Dir: "/:Zoë/:Fête/:", File: "Fête.flac"}, name: "unicode", path: "/Zoë/Fête/Fête.flac"},
			{loc: traktor.Location{Dir: "/:AC/DC/:", File: "Back/Black.mp3"}, name: "slash in a name", path: "/AC:DC/Back:Black.mp3"},
			{loc: traktor.Location{Dir: "/:Vol: 2/:", File: "a.mp3"}, name: "colon in a name", path: "/Vol: 2/a.mp3"},
			{loc: traktor.Location{Dir: "/:Users/:dj/:", Volume: "Macintosh HD"}, name: "no file"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.path, tc.loc.Path())
			})
		}
	})
	t.Run("key", func(t *testing.T) {
		require.Equal(t, "Macintosh HD/:Users/:dj/:a.mp3", traktor.Location{Dir: "/:Users/:dj/:", File: "a.mp3", Volume: "Macintosh HD"}.Key())
	})
}

func TestParseMap(t *testing.T) {
	t.Run("maps", func(t *testing.T) {
		for _, tc := range []struct {
			in   string
			name string
			want traktor.Map
		}{
			{in: "/Users/dj/Music=/Volumes/Music", name: "paths", want: traktor.Map{New: "/Volumes/Music", Old: "/Users/dj/Music"}},
			{in: "/Users/dj/Music/=/Volumes/Music/", name: "trailing slashes", want: traktor.Map{New: "/Volumes/Music", Old: "/Users/dj/Music"}},
			{in: "My Disk=/Volumes/My Disk", name: "volume", want: traktor.Map{New: "/Volumes/My Disk", Old: "My Disk"}},
			{in: "/=/Volumes/Old", name: "root", want: traktor.Map{New: "/Volumes/Old", Old: "/"}},
			{in: "/a=b=c", name: "equals in new", want: traktor.Map{New: "b=c", Old: "/a"}},
			{in: "/a", name: "no equals"},
			{in: "=/b", name: "no old"},
			{in: "/a=", name: "no new"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m, err := traktor.ParseMap(tc.in)
				if tc.want == (traktor.Map{}) {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				require.Equal(t, tc.want, m)
			})
		}
	})
}

func TestResolve(t *testing.T) {
	music := traktor.Location{Dir: "/:Users/:dj/:Music/:", File: "a.mp3", Volume: "Macintosh HD"}
	disk := traktor.Location{Dir: "/:Crates/:", File: "b.mp3", Volume: "My Disk"}
	t.Run("paths", func(t *testing.T) {
		for _, tc := range []struct {
			loc  traktor.Location
			maps []traktor.Map
			name string
			want string
		}{
			{loc: music, name: "no maps", want: "/Users/dj/Music/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/new", Old: "/Users/dj"}}, name: "prefix", want: "/new/Music/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/first", Old: "/Users/dj/Music"}, {New: "/second", Old: "/Users"}}, name: "first match wins", want: "/first/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/second", Old: "/Users"}, {New: "/first", Old: "/Users/dj/Music"}}, name: "order", want: "/second/dj/Music/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/new", Old: "/Users/dj/Mus"}}, name: "whole names only", want: "/Users/dj/Music/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/new", Old: "/users/DJ/music"}}, name: "case", want: "/new/a.mp3"},
			{loc: traktor.Location{Dir: "/:Zoe\u0308/:", File: "a.mp3"}, maps: []traktor.Map{{New: "/new", Old: "/Zo\u00eb"}}, name: "normal forms", want: "/new/a.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/new.mp3", Old: "/Users/dj/Music/a.mp3"}}, name: "whole path", want: "/new.mp3"},
			{loc: disk, maps: []traktor.Map{{New: "/Volumes/My Disk", Old: "My Disk"}}, name: "volume", want: "/Volumes/My Disk/Crates/b.mp3"},
			{loc: disk, maps: []traktor.Map{{New: "/x", Old: "My Disk/Crates"}}, name: "volume and folder", want: "/x/b.mp3"},
			{loc: disk, maps: []traktor.Map{{New: "/x/", Old: "My Disk/Crates/"}}, name: "trailing slashes", want: "/x/b.mp3"},
			{loc: music, maps: []traktor.Map{{New: "/x", Old: "My Disk"}}, name: "other volume", want: "/Users/dj/Music/a.mp3"},
			{loc: disk, maps: []traktor.Map{{New: "/x", Old: "/"}}, name: "any volume", want: "/x/Crates/b.mp3"},
			{loc: traktor.Location{Dir: "/:Users/:", Volume: "HD"}, maps: []traktor.Map{{New: "/x", Old: "/"}}, name: "no file"},
			{loc: traktor.Location{Dir: "/:Users/:dj/:", File: "a.mp3", Volume: "C:"}, name: "windows drive", want: "C:/Users/dj/a.mp3"},
			{loc: traktor.Location{Dir: "/:Users/:dj/:", File: "a.mp3", Volume: "C:"}, maps: []traktor.Map{{New: "/x", Old: "C:/Users"}}, name: "windows drive map", want: "/x/dj/a.mp3"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, filepath.FromSlash(tc.want), traktor.Options{Maps: tc.maps}.Resolve(tc.loc))
			})
		}
	})
}

func TestResolveVolumes(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(traktor.SetVolumes(filepath.Join(root, "Volumes")))
	touch(t, root, "Volumes/BIG CAT/Music/x.mp3", "Volumes/BIG CAT/Music/both.mp3", "Music/both.mp3")
	written := filepath.ToSlash(root)
	t.Run("paths", func(t *testing.T) {
		for _, tc := range []struct {
			loc  traktor.Location
			name string
			want string
		}{
			{loc: traktor.Location{Dir: "/:Music/:", File: "x.mp3", Volume: "BIG CAT"}, name: "on its volume", want: filepath.Join(root, "Volumes", "BIG CAT", "Music", "x.mp3")},
			{loc: traktor.Location{Dir: "/:Music/:", File: "gone.mp3", Volume: "BIG CAT"}, name: "nowhere", want: filepath.FromSlash("/Music/gone.mp3")},
			{loc: traktor.Location{Dir: strings.ReplaceAll(written, "/", "/:") + "/:Music/:", File: "both.mp3", Volume: "BIG CAT"}, name: "as written first", want: filepath.Join(root, "Music", "both.mp3")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.want, traktor.Options{}.Resolve(tc.loc))
			})
		}
	})
}

func TestSamePath(t *testing.T) {
	entry := func(title, volume string) traktor.Entry {
		return traktor.Entry{Location: traktor.Location{Dir: "/:Music/:", File: "01.mp3", Volume: volume}, Title: title}
	}
	c := traktor.Collection{Entries: []traktor.Entry{entry("One", "DISK A"), entry("Two", "DISK B"), entry("One again", "DISK A")}}
	t.Run("two disks", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			want []string
			with []string
		}{
			{name: "both gone", want: []string{"One", "Two"}},
			{name: "one there", want: []string{"One", "Two"}, with: []string{"DISK B/Music/01.mp3"}},
			{name: "both there", want: []string{"One", "Two"}, with: []string{"DISK A/Music/01.mp3", "DISK B/Music/01.mp3"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				t.Cleanup(traktor.SetVolumes(root))
				touch(t, root, tc.with...)
				lib, skipped := toCDB(t, c, traktor.Options{Root: root})
				var titles []string
				for _, ct := range lib.CatalogTracks {
					titles = append(titles, *ct.Title)
				}
				require.Equal(t, tc.want, titles)
				require.Len(t, skipped.Entries[traktor.SkipDuplicate], 1)
				db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "main.cdb"))
				require.NoError(t, err)
				defer db.Close()
				require.NoError(t, cdb.Save(t.Context(), db, lib))
				require.NoError(t, cdb.Validate(t.Context(), db))
			})
		}
	})
}

func TestToCDB(t *testing.T) {
	opts := fixtureOptions(t)
	lib, skipped := toCDB(t, read(t), opts)
	catalog := lib.Catalogs[0]
	t.Run("catalog", func(t *testing.T) {
		require.Len(t, lib.Catalogs, 1)
		require.Equal(t, traktor.CatalogKind, catalog.Kind)
		require.Equal(t, "testdata", *catalog.Name, "Traktor's collection.nml is named by its folder")
		require.Contains(t, *catalog.SourceUri, "file:///")
		require.Contains(t, *catalog.SourceUri, "collection.nml")
	})
	t.Run("imported", func(t *testing.T) {
		var titles []string
		for _, ct := range lib.CatalogTracks {
			titles = append(titles, *ct.Title)
		}
		require.Equal(t, []string{"Opening & Closing", "Fête", "Gone", "On the disk", "Elsewhere"}, titles, "entries whose file is missing or elsewhere come in too")
		require.Len(t, lib.Tracks, 5)
	})
	t.Run("fields", func(t *testing.T) {
		ct, track := lib.CatalogTracks[0], lib.Tracks[0]
		require.Equal(t, track.Uuid, ct.TrackUuid)
		require.Equal(t, catalog.Uuid, ct.CatalogUuid)
		require.Equal(t, traktor.Provider, ct.Provider)
		require.Equal(t, "The Band", *ct.Artist)
		require.Equal(t, "Debut", *ct.Album)
		require.Equal(t, "Darkwave", *ct.Genre)
		require.Equal(t, "Warm up", *ct.Comment)
		require.Equal(t, "Mute", *ct.RecordLabel)
		require.Equal(t, "Jane Doe", *ct.Remixer)
		require.Equal(t, int64(12000), *ct.Bpm100)
		require.Equal(t, "8A", *ct.Key)
		require.Equal(t, int64(80), *ct.Rating)
		require.Equal(t, int64(11), *ct.PlayCount)
		require.Equal(t, int64(1993), *ct.Year)
		require.Equal(t, int64(1), *ct.TrackNumber)
		require.Equal(t, int64(4), *ct.Duration)
		require.Equal(t, int64(320), *ct.Bitrate)
		require.Equal(t, int64(len("audio")), *ct.FileSize, "the size is the file's, not Traktor's rounded one")
		require.Equal(t, time.Date(2016, 8, 9, 0, 0, 0, 0, time.UTC), ct.AddedAt.UTC())
		require.Equal(t, time.Date(1993, 4, 12, 0, 0, 0, 0, time.UTC), ct.ReleasedAt.UTC())
		require.NotNil(t, ct.ObservedAt)
		require.JSONEq(t, `{"location":"Macintosh HD/:Users/:dj/:Music/:The Band/:Debut/:01 Opening & Closing.mp3"}`, *ct.ExternalIds)
		require.Equal(t, ct.Bpm100, track.Bpm100)
		require.Equal(t, ct.Key, track.Key)
		require.Equal(t, ct.Rating, track.Rating)
		require.Equal(t, ct.Duration, track.Duration)
		require.Equal(t, ct.RecordLabel, track.RecordLabel)
		require.Equal(t, ct.Year, track.Year)
		require.NotNil(t, track.RemixerUuid)
		require.NotNil(t, track.AlbumUuid)
	})
	t.Run("year only", func(t *testing.T) {
		ct := lib.CatalogTracks[1]
		require.Equal(t, int64(2001), *ct.Year)
		require.Nil(t, ct.ReleasedAt, "Traktor writes January 1 for a year alone")
		require.Equal(t, "4A", *ct.Key)
		require.Equal(t, int64(20), *ct.Rating)
	})
	t.Run("paths", func(t *testing.T) {
		require.Equal(t, "Music/The Band/Debut/01 Opening & Closing.mp3", *lib.Tracks[0].FilePath)
		require.Equal(t, "01 Opening & Closing.mp3", *lib.Tracks[0].FileName)
		require.Equal(t, "Music/Zoë/AC:DC Covers/Fête.mp3", *lib.Tracks[1].FilePath)
		require.Equal(t, "Disk/Crates/disk.wav", *lib.Tracks[3].FilePath)
		require.Equal(t, lib.Tracks[0].FilePath, lib.CatalogTracks[0].FilePath)
		require.Equal(t, "file:///Users/dj/Music/The%20Band/Debut/01%20Opening%20&%20Closing.mp3", *lib.CatalogTracks[0].FileUri, "the location the collection names, before the maps")
		require.Equal(t, "file:///Crates/disk.wav", *lib.CatalogTracks[3].FileUri)
	})
	t.Run("without a file", func(t *testing.T) {
		for i, title := range map[int]string{2: "Gone", 4: "Elsewhere"} {
			ct, track := lib.CatalogTracks[i], lib.Tracks[i]
			require.Equal(t, title, *ct.Title)
			require.Nil(t, track.FilePath)
			require.Nil(t, track.FileName)
			require.Nil(t, track.FileSize)
			require.Nil(t, ct.FileSize)
		}
		require.Equal(t, "/Users/dj/Music/gone.mp3", *lib.CatalogTracks[2].FilePath, "the catalog keeps the path the collection names")
		require.Equal(t, "gone.mp3", *lib.CatalogTracks[2].FileName)
		require.Equal(t, "file:///Users/dj/Music/gone.mp3", *lib.CatalogTracks[2].FileUri)
		require.Equal(t, int64(12800), *lib.Tracks[2].Bpm100)
		require.Equal(t, lib.Tracks[2].Uuid, lib.Analyses[2].TrackUuid, "its analysis comes in too")
	})
	t.Run("skipped", func(t *testing.T) {
		titles := func(entries map[string][]traktor.SkippedEntry) map[string][]string {
			out := map[string][]string{}
			for reason, entries := range entries {
				for _, e := range entries {
					out[reason] = append(out[reason], e.Entry.Title)
				}
			}
			return out
		}
		require.Equal(t, map[string][]string{traktor.SkipDuplicate: {"Opening again", "Twice"}}, titles(skipped.Entries))
		require.Equal(t, map[string][]string{traktor.FileMissing: {"Gone"}, traktor.FileOutside: {"Elsewhere"}}, titles(skipped.NoFile))
		require.Equal(t, filepath.Join(opts.Root, "Music", "gone.mp3"), skipped.NoFile[traktor.FileMissing][0].File)
	})
	t.Run("playlist tree", func(t *testing.T) {
		names := map[string]string{}
		for _, p := range lib.CatalogPlaylists {
			names[p.Uuid] = p.Name
		}
		type node struct {
			entries  int
			kind     string
			parent   string
			position int64
		}
		got := map[string]node{}
		for _, p := range lib.CatalogPlaylists {
			n := node{kind: p.Kind, position: p.Position}
			if p.ParentUuid != nil {
				n.parent = names[*p.ParentUuid]
			}
			for _, e := range lib.CatalogPlaylistTracks {
				if e.PlaylistUuid == p.Uuid {
					n.entries++
				}
			}
			got[p.Name] = n
		}
		require.Equal(t, map[string]node{
			"Empty":       {kind: "playlist", position: 2},
			"Friday":      {entries: 4, kind: "playlist", parent: "Sets", position: 1},
			"Lost":        {entries: 1, kind: "playlist", parent: "Sets", position: 2},
			"Preparation": {entries: 1, kind: "playlist", position: 3},
			"Sets":        {kind: "folder", position: 1},
			"_LOOPS":      {kind: "playlist", position: 4},
			"_RECORDINGS": {kind: "playlist", position: 5},
		}, got)
	})
	t.Run("playlist entries", func(t *testing.T) {
		var friday string
		for _, p := range lib.CatalogPlaylists {
			if p.Name == "Friday" {
				friday = p.Uuid
			}
		}
		var tracks []string
		for _, e := range lib.CatalogPlaylistTracks {
			if e.PlaylistUuid == friday {
				tracks = append(tracks, e.CatalogTrackUuid)
			}
		}
		fete, opening, gone := lib.CatalogTracks[1].Uuid, lib.CatalogTracks[0].Uuid, lib.CatalogTracks[2].Uuid
		require.Equal(t, []string{fete, gone, opening, fete}, tracks, "a duplicate's entry is its file's track, and a missing file's entry stays")
		require.Equal(t, []traktor.PlaylistEntry{
			{Key: "Macintosh HD/:Users/:dj/:Music/:never.mp3", Playlist: "Sets/Friday", Reason: traktor.SkipUnknown},
		}, skipped.PlaylistEntries)
		require.Equal(t, []string{"Fast"}, skipped.SmartPlaylists, "by name, as the iTunes import reports them")
	})
	t.Run("cues", func(t *testing.T) {
		require.Len(t, lib.Analyses, 3)
		a := lib.Analyses[0]
		require.Equal(t, lib.Tracks[0].Uuid, a.TrackUuid)
		require.Equal(t, int64(1), a.Selected)
		require.Equal(t, traktor.Provider, *a.Provider)
		require.Equal(t, int64(12000), *a.Bpm100)
		require.Equal(t, "8A", *a.Key)
		src := new(traktor.Provider)
		require.Equal(t, []cdb.Cue{
			{AnalysisUuid: a.Uuid, Comment: new("AutoGrid"), CueIndex: 0, HotCue: new(int64(1)), Kind: new(traktor.CueHot), Source: src, TimeMs: new(int64(750))},
			{AnalysisUuid: a.Uuid, CueIndex: 1, HotCue: new(int64(2)), Kind: new(traktor.CueHot), Source: src, TimeMs: new(int64(1000))},
			{AnalysisUuid: a.Uuid, Comment: new("Drop"), CueIndex: 2, Kind: new(traktor.CueMemory), Source: src, TimeMs: new(int64(1500))},
			{AnalysisUuid: a.Uuid, CueIndex: 3, Kind: new(traktor.CueFadeIn), Source: src, TimeMs: new(int64(100))},
			{AnalysisUuid: a.Uuid, CueIndex: 4, HotCue: new(int64(5)), Kind: new(traktor.CueFadeOut), Source: src, TimeMs: new(int64(3000))},
			{AnalysisUuid: a.Uuid, CueIndex: 5, HotCue: new(int64(3)), Kind: new(traktor.CueLoad), Source: src, TimeMs: new(int64(500))},
			{AnalysisUuid: a.Uuid, Comment: new("Roll"), CueIndex: 6, HotCue: new(int64(9)), Kind: new(traktor.CueHot), LoopTimeMs: new(int64(2501)), Source: src, TimeMs: new(int64(2000))},
		}, lib.Cues)
	})
	t.Run("beat grid", func(t *testing.T) {
		require.Len(t, lib.BeatGrids, 1)
		require.Equal(t, lib.Analyses[0].Uuid, lib.BeatGrids[0].AnalysisUuid)
		beats, err := cdb.DecodeBeats(lib.BeatGrids[0].BeatsJson)
		require.NoError(t, err)
		require.Equal(t, []cdb.Beat{
			{4, 12000, 250, 250000}, {1, 12000, 750, 750000}, {2, 12000, 1250, 1250000}, {3, 12000, 1750, 1750000},
			{4, 12000, 2250, 2250000}, {1, 12000, 2750, 2750000}, {2, 12000, 3250, 3250000},
		}, beats)
	})
	t.Run("key alone", func(t *testing.T) {
		require.Equal(t, lib.Tracks[1].Uuid, lib.Analyses[1].TrackUuid, "a key alone makes an analysis")
	})
}

func TestGrid(t *testing.T) {
	t.Run("markers", func(t *testing.T) {
		for _, tc := range []struct {
			bpm     float64
			markers []float64
			name    string
			seconds float64
			want    []cdb.Beat
		}{
			{bpm: 120, markers: []float64{100.25}, name: "fractions", seconds: 1.2, want: []cdb.Beat{{1, 12000, 100, 100250}, {2, 12000, 600, 600250}, {3, 12000, 1100, 1100250}}},
			{bpm: 60, markers: []float64{2500, 500}, name: "markers restart the grid", seconds: 4, want: []cdb.Beat{{1, 6000, 500, 500000}, {2, 6000, 1500, 1500000}, {1, 6000, 2500, 2500000}, {2, 6000, 3500, 3500000}}},
			{bpm: 60, markers: []float64{-1500}, name: "marker before the start", seconds: 2, want: []cdb.Beat{{3, 6000, 500, 500000}, {4, 6000, 1500, 1500000}}},
			{bpm: 60, markers: []float64{3500}, name: "beats before the marker", seconds: 4, want: []cdb.Beat{{2, 6000, 500, 500000}, {3, 6000, 1500, 1500000}, {4, 6000, 2500, 2500000}, {1, 6000, 3500, 3500000}}},
			{markers: []float64{0}, name: "no tempo", seconds: 4},
			{bpm: 120, name: "no marker", seconds: 4},
			{bpm: 120, markers: []float64{0}, name: "no length"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := traktor.Entry{BPM: tc.bpm, Playtime: tc.seconds}
				for _, m := range tc.markers {
					e.Cues = append(e.Cues, traktor.Cue{HotCue: -1, Start: m, Type: traktor.CueTypeGrid})
				}
				lib, _ := one(t, e)
				if tc.want == nil {
					require.Empty(t, lib.BeatGrids)
					return
				}
				require.Len(t, lib.BeatGrids, 1)
				beats, err := cdb.DecodeBeats(lib.BeatGrids[0].BeatsJson)
				require.NoError(t, err)
				require.Equal(t, tc.want, beats)
			})
		}
	})
}

func TestGridMarkers(t *testing.T) {
	t.Run("hot cue slots", func(t *testing.T) {
		for _, tc := range []struct {
			hot  int64
			name string
			want *int64
		}{
			{hot: -1, name: "grid only"},
			{hot: 0, name: "slot A", want: new(int64(1))},
			{hot: 3, name: "slot D", want: new(int64(5))},
			{hot: 7, name: "slot H", want: new(int64(9))},
			{hot: 8, name: "past the last slot"},
			{hot: 99999999999, name: "far past the last slot"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				lib, _ := one(t, traktor.Entry{BPM: 120, Cues: []traktor.Cue{{HotCue: tc.hot, Name: "Beat Marker", Start: 250, Type: traktor.CueTypeGrid}}, Playtime: 2})
				require.Len(t, lib.BeatGrids, 1, "a grid marker always feeds the grid")
				if tc.want == nil {
					require.Empty(t, lib.Cues)
					return
				}
				require.Len(t, lib.Cues, 1)
				require.Equal(t, tc.want, lib.Cues[0].HotCue)
				require.Equal(t, traktor.CueHot, *lib.Cues[0].Kind)
				require.Equal(t, int64(250), *lib.Cues[0].TimeMs)
				require.Equal(t, "Beat Marker", *lib.Cues[0].Comment)
			})
		}
	})
}

func TestCueSlots(t *testing.T) {
	t.Run("out of range", func(t *testing.T) {
		for _, tc := range []struct {
			hot  int64
			name string
		}{
			{hot: 8, name: "slot 8"},
			{hot: 99999999999, name: "huge slot"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				lib, _ := one(t, traktor.Entry{Cues: []traktor.Cue{{HotCue: tc.hot, Start: 1000, Type: traktor.CueTypeCue}}})
				require.Len(t, lib.Cues, 1)
				require.Nil(t, lib.Cues[0].HotCue)
				require.Equal(t, traktor.CueMemory, *lib.Cues[0].Kind)
			})
		}
	})
}

func TestDamagedGrid(t *testing.T) {
	t.Run("finishes", func(t *testing.T) {
		for _, tc := range []struct {
			beats    int
			bpm      float64
			marker   float64
			name     string
			playtime float64
		}{
			{bpm: 120, marker: -1e300, name: "marker far before the start", playtime: 300},
			{bpm: 120, marker: 1e300, name: "marker far after the end", playtime: 300},
			{bpm: 120, marker: 1e15, name: "marker after the end", playtime: 300},
			{bpm: 120, marker: -1e15, name: "marker before the start", playtime: 300},
			{bpm: 655, marker: 0, name: "fastest tempo for years", playtime: 2000000000},
			{beats: 600, bpm: 120, marker: 0, name: "five minutes", playtime: 300},
		} {
			t.Run(tc.name, func(t *testing.T) {
				done := make(chan cdb.Library)
				go func() {
					lib, _ := one(t, traktor.Entry{BPM: tc.bpm, Cues: []traktor.Cue{{HotCue: -1, Start: tc.marker, Type: traktor.CueTypeGrid}}, Playtime: tc.playtime})
					done <- lib
				}()
				select {
				case lib := <-done:
					if tc.beats == 0 {
						require.Empty(t, lib.BeatGrids)
						return
					}
					beats, err := cdb.DecodeBeats(lib.BeatGrids[0].BeatsJson)
					require.NoError(t, err)
					require.Len(t, beats, tc.beats)
				case <-time.After(5 * time.Second):
					t.Fatal("the grid never finishes")
				}
			})
		}
	})
	t.Run("canceled", func(t *testing.T) {
		for _, tc := range []struct {
			cues []traktor.Cue
			name string
		}{
			{cues: []traktor.Cue{{HotCue: 0, Start: 1000, Type: traktor.CueTypeCue}}, name: "while reading cues"},
			{name: "while laying the grid"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				touch(t, root, "a.mp3")
				e := traktor.Entry{BPM: 120, Cues: append(tc.cues, traktor.Cue{HotCue: -1, Type: traktor.CueTypeGrid}), Location: traktor.Location{Dir: "/:", File: "a.mp3", Volume: "HD"}, Playtime: 300}
				ctx := &cancelAfter{Context: t.Context(), checks: 1}
				if tc.cues == nil {
					ctx.checks = 1 + len(e.Cues)
				}
				_, _, err := traktor.ToCDB(ctx, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
				require.ErrorIs(t, err, context.Canceled)
			})
		}
	})
}

// ! cancelAfter is a context canceled once its Err has been checked a number of times.
type cancelAfter struct {
	context.Context
	checks int
}

func (c *cancelAfter) Err() error {
	if c.checks--; c.checks < 0 {
		return context.Canceled
	}
	return nil
}

func TestNoLocation(t *testing.T) {
	t.Run("entries without a location", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "a.mp3")
		c := traktor.Collection{Entries: []traktor.Entry{
			{Location: traktor.Location{Dir: "/:", File: "a.mp3", Volume: "HD"}, Title: "Here"},
			{Title: "First"},
			{Title: "Second"},
		}}
		_, skipped := toCDB(t, c, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
		require.Len(t, skipped.Entries[traktor.SkipNoLocation], 2, "entries without a location are not duplicates of each other")
		require.Empty(t, skipped.Entries[traktor.SkipDuplicate])
	})
}

func TestBitrate(t *testing.T) {
	t.Run("formats", func(t *testing.T) {
		for _, tc := range []struct {
			bitrate int64
			file    string
			name    string
			want    int64
		}{
			{bitrate: 2822400, file: "a.m4a", name: "aac at an impossible rate"},
			{bitrate: 2822400, file: "a.MP3", name: "mp3 at an impossible rate"},
			{bitrate: 2822400, file: "a.wma", name: "wma at an impossible rate"},
			{bitrate: 2822400, file: "a.mp4", name: "mp4 at an impossible rate"},
			{bitrate: 1411200, file: "a.ogg", name: "lossy at a cd's rate", want: 1411},
			{bitrate: 256000, file: "a.m4a", name: "aac", want: 256},
			{bitrate: 2822400, file: "a.wav", name: "pcm", want: 2822},
			{bitrate: 4608000, file: "a.flac", name: "lossless", want: 4608},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				touch(t, root, tc.file)
				e := traktor.Entry{Bitrate: tc.bitrate, Location: traktor.Location{Dir: "/:", File: tc.file, Volume: "HD"}}
				lib, _ := toCDB(t, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
				if tc.want == 0 {
					require.Nil(t, lib.Tracks[0].Bitrate)
					return
				}
				require.Equal(t, tc.want, *lib.Tracks[0].Bitrate)
			})
		}
	})
}

func TestNotANumber(t *testing.T) {
	t.Run("tempo and length", func(t *testing.T) {
		for _, tc := range []struct {
			bpm      float64
			name     string
			playtime float64
		}{
			{bpm: math.NaN(), name: "nan", playtime: math.NaN()},
			{bpm: math.Inf(1), name: "infinite", playtime: math.Inf(1)},
			{bpm: math.Inf(-1), name: "negative infinity", playtime: math.Inf(-1)},
			{name: "zero"},
			{bpm: -120, name: "negative", playtime: -4},
			{bpm: 1e300, name: "huge", playtime: 1e300},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cues := []traktor.Cue{{HotCue: -1, Start: 0, Type: traktor.CueTypeGrid}, {HotCue: 0, Len: math.NaN(), Start: math.NaN(), Type: traktor.CueTypeLoop}}
				lib, track := one(t, traktor.Entry{BPM: tc.bpm, Cues: cues, Playtime: tc.playtime})
				require.Nil(t, track.Bpm100)
				require.Nil(t, track.Duration)
				require.Empty(t, lib.BeatGrids)
				require.Empty(t, lib.Cues)
			})
		}
	})
}

func TestDamagedCues(t *testing.T) {
	t.Run("no position", func(t *testing.T) {
		for _, tc := range []struct{ name, start string }{{name: "unreadable", start: `START="junk"`}, {name: "empty", start: `START=""`}, {name: "missing"}} {
			t.Run(tc.name, func(t *testing.T) {
				c, err := traktor.Read(t.Context(), strings.NewReader(`<NML VERSION="19"><COLLECTION><ENTRY TITLE="a"><LOCATION DIR="/:" FILE="a.mp3" VOLUME="HD"></LOCATION>`+
					`<INFO PLAYTIME_FLOAT="4"></INFO><TEMPO BPM="120"></TEMPO><CUE_V2 TYPE="0" `+tc.start+` HOTCUE="0"></CUE_V2><CUE_V2 TYPE="4" `+tc.start+` HOTCUE="-1"></CUE_V2>`+
					`<CUE_V2 TYPE="0" START="0" HOTCUE="1"></CUE_V2></ENTRY></COLLECTION></NML>`))
				require.NoError(t, err)
				lib, skipped := toCDB(t, c, traktor.Options{Root: t.TempDir()})
				require.Len(t, lib.Cues, 1, "a cue at the start of the track stays")
				require.Equal(t, int64(2), *lib.Cues[0].HotCue)
				require.Empty(t, lib.BeatGrids)
				require.Len(t, skipped.Cues, 2)
			})
		}
	})
}

func TestArtists(t *testing.T) {
	t.Run("case and normalization", func(t *testing.T) {
		root := t.TempDir()
		var c traktor.Collection
		for i, artist := range []string{"Vive La F\u00eate", "Vive La Fe\u0302te", "SCOOTER", "Scooter"} {
			file := strconv.Itoa(i) + ".mp3"
			touch(t, root, file)
			c.Entries = append(c.Entries, traktor.Entry{Artist: artist, Location: traktor.Location{Dir: "/:", File: file, Volume: "HD"}})
		}
		lib, _ := toCDB(t, c, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
		var names []string
		for _, a := range lib.Artists {
			names = append(names, *a.Name)
		}
		require.Equal(t, []string{"Vive La F\u00eate", "SCOOTER"}, names)
		require.Equal(t, lib.Tracks[0].ArtistUuid, lib.Tracks[1].ArtistUuid)
		require.Equal(t, lib.Tracks[2].ArtistUuid, lib.Tracks[3].ArtistUuid)
		require.Equal(t, "Vive La Fe\u0302te", *lib.CatalogTracks[1].Artist, "the catalog keeps each entry's own spelling")
	})
}

func TestRanking(t *testing.T) {
	t.Run("stars", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			ranking int64
			want    int64
		}{
			{name: "none", ranking: 0, want: 0},
			{name: "one star", ranking: 51, want: 20},
			{name: "two stars", ranking: 102, want: 40},
			{name: "two and a half stars", ranking: 128, want: 50},
			{name: "three stars", ranking: 153, want: 60},
			{name: "four stars", ranking: 204, want: 80},
			{name: "four and a half stars", ranking: 229, want: 90},
			{name: "five stars", ranking: 255, want: 100},
			{name: "beyond five stars", ranking: 300, want: 100},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, track := one(t, traktor.Entry{Ranking: tc.ranking})
				if tc.want == 0 {
					require.Nil(t, track.Rating)
					return
				}
				require.Equal(t, tc.want, *track.Rating)
			})
		}
	})
}

func TestKey(t *testing.T) {
	t.Run("notations", func(t *testing.T) {
		for _, tc := range []struct {
			key     string
			musical *int64
			name    string
			want    string
		}{
			{musical: new(int64(0)), name: "C", want: "8B"},
			{musical: new(int64(1)), name: "Db", want: "3B"},
			{musical: new(int64(7)), name: "G", want: "9B"},
			{musical: new(int64(11)), name: "B", want: "1B"},
			{musical: new(int64(12)), name: "Cm", want: "5A"},
			{musical: new(int64(21)), name: "Am", want: "8A"},
			{musical: new(int64(23)), name: "Bm", want: "10A"},
			{key: "1m", musical: new(int64(24)), name: "number out of range", want: "8A"},
			{key: "6d", name: "open key major", want: "1B"},
			{key: "12m", name: "open key minor", want: "7A"},
			{key: "11A", name: "camelot", want: "11A"},
			{key: "F#m", name: "name", want: "11A"},
			{key: "Amin", name: "minor by name", want: "8A"},
			{key: "Cmaj", name: "major by name", want: "8B"},
			{key: "G#min", name: "sharp minor", want: "1A"},
			{key: "A#maj", name: "sharp major", want: "6B"},
			{key: "am", name: "lower case", want: "8A"},
			{key: "C#m", name: "sharp m", want: "12A"},
			{key: "Dbmaj", name: "flat major", want: "3B"},
			{key: "13m", name: "unknown"},
			{name: "none"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, track := one(t, traktor.Entry{Key: tc.key, MusicalKey: tc.musical})
				if tc.want == "" {
					require.Nil(t, track.Key)
					return
				}
				require.Equal(t, tc.want, *track.Key)
			})
		}
	})
}

func TestLibraryFolder(t *testing.T) {
	t.Run("case and normalization", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "lib/Zoe\u0308/a.mp3")
		e := traktor.Entry{Location: traktor.Location{Dir: "/:Zoe\u0308/:", File: "a.mp3", Volume: "HD"}, Title: "A"}
		lib, skipped := toCDB(t, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: filepath.Join(root, "lib"), Old: "/"}}, Root: filepath.Join(root, "LIB")})
		require.Empty(t, skipped.Entries)
		require.Empty(t, skipped.NoFile)
		require.Len(t, lib.Tracks, 1)
		require.Equal(t, "Zoe\u0308/a.mp3", *lib.Tracks[0].FilePath, "the path below the folder is kept as written")
	})
}

func TestImport(t *testing.T) {
	t.Run("valid library", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		catalog, report, err := importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: fixtureOptions(t)})
		require.NoError(t, err)
		require.Equal(t, traktor.CatalogKind, catalog.Kind)
		require.Equal(t, []string{"1 missing file", "1 file outside the library folder"}, []string{report.NoFile[0].String(), report.NoFile[1].String()})
		require.Equal(t, []string{"Sets/Friday: Macintosh HD/:Users/:dj/:Music/:never.mp3 (unknown)"}, report.Skipped[2].Items)
		got, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, got.CatalogTracks, 5)
		require.Len(t, got.CatalogPlaylists, 7)
		require.Len(t, got.Cues, 7)
		require.Len(t, got.BeatGrids, 1)
	})
	t.Run("already imported", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		opts := fixtureOptions(t)
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: opts})
		require.NoError(t, err)
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: opts})
		require.ErrorIs(t, err, importer.ErrImported)
	})
	t.Run("copy into a second library", func(t *testing.T) {
		data, err := os.ReadFile(fixture)
		require.NoError(t, err)
		copied := filepath.Join(t.TempDir(), "collection.nml")
		require.NoError(t, os.WriteFile(copied, data, 0o644))
		opts := fixtureOptions(t)
		first, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer first.Close()
		_, _, err = importer.Import(t.Context(), first, traktor.Source{File: fixture, Options: opts})
		require.NoError(t, err)
		_, _, err = importer.Import(t.Context(), first, traktor.Source{File: copied, Options: opts})
		require.ErrorIs(t, err, importer.ErrHasTracks)
		second, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer second.Close()
		catalog, _, err := importer.Import(t.Context(), second, traktor.Source{File: copied, Options: opts})
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(*catalog.SourceUri, filepath.ToSlash(copied)), *catalog.SourceUri)
		var tracks int
		require.NoError(t, second.QueryRowContext(t.Context(), "SELECT count(*) FROM tracks").Scan(&tracks))
		require.Equal(t, 5, tracks)
	})
	t.Run("no file found", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: traktor.Options{Root: t.TempDir()}})
		require.ErrorIs(t, err, traktor.ErrNoFiles)
		require.ErrorContains(t, err, "use -map to say where its files are now")
		var catalogs, tracks int
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM catalogs WHERE kind = ?), (SELECT count(*) FROM tracks)", traktor.CatalogKind).Scan(&catalogs, &tracks))
		require.Zero(t, catalogs, "nothing is saved, so the import can run again")
		require.Zero(t, tracks)
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: fixtureOptions(t)})
		require.NoError(t, err)
	})
	t.Run("empty collection", func(t *testing.T) {
		nml := filepath.Join(t.TempDir(), "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<NML VERSION="19"><COLLECTION ENTRIES="0"></COLLECTION></NML>`), 0o644))
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		catalog, _, err := importer.Import(t.Context(), db, traktor.Source{File: nml, Options: traktor.Options{Root: t.TempDir()}})
		require.NoError(t, err, "an empty collection comes in empty, as an iTunes export with no tracks does")
		require.Equal(t, traktor.CatalogKind, catalog.Kind)
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		lib, _, err := traktor.ToCDB(ctx, read(t), fixtureOptions(t))
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, lib.Tracks)
	})
	t.Run("library with other tracks", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		_, err = db.ExecContext(t.Context(), "INSERT INTO tracks (uuid) VALUES (?)", cdb.NewUUID())
		require.NoError(t, err)
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: fixtureOptions(t)})
		require.ErrorIs(t, err, importer.ErrHasTracks)
	})
	t.Run("no library folder", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: fixture, Options: traktor.Options{}})
		require.ErrorContains(t, err, "no library folder")
	})
	t.Run("missing collection", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		_, _, err = importer.Import(t.Context(), db, traktor.Source{File: filepath.Join(t.TempDir(), "collection.nml"), Options: fixtureOptions(t)})
		require.ErrorIs(t, err, os.ErrNotExist)
	})
	t.Run("windows source", func(t *testing.T) {
		root := t.TempDir()
		touch(t, root, "a.mp3")
		c := traktor.Collection{
			Entries: []traktor.Entry{{Location: traktor.Location{Dir: "/:Users/:dj/:Music/:", File: "a.mp3", Volume: "C:"}}},
			Path:    "C:/Users/dj/Documents/Native Instruments/Traktor 3.4.0/collection.nml",
		}
		lib, _ := toCDB(t, c, traktor.Options{Maps: []traktor.Map{{New: root, Old: "C:/Users/dj/Music"}}, Root: root})
		require.Equal(t, "file:///C:/Users/dj/Documents/Native%20Instruments/Traktor%203.4.0/collection.nml", *lib.Catalogs[0].SourceUri)
		require.Equal(t, "Traktor 3.4.0", *lib.Catalogs[0].Name)
		require.Len(t, lib.CatalogTracks, 1)
		require.Equal(t, "file:///C:/Users/dj/Music/a.mp3", *lib.CatalogTracks[0].FileUri)
		require.Equal(t, "a.mp3", *lib.Tracks[0].FilePath)
	})
}

func TestTotals(t *testing.T) {
	t.Run("read", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "collection.nml")
		require.NoError(t, os.WriteFile(path, []byte(`<?xml version="1.0" encoding="UTF-8" standalone="no" ?>
<NML VERSION="19"><HEAD COMPANY="www.native-instruments.com" PROGRAM="Traktor"></HEAD>
<COLLECTION ENTRIES="3">
<ENTRY TITLE="Third"><LOCATION DIR="/:" FILE="a.mp3" VOLUME="HD"></LOCATION><ALBUM OF_TRACKS="12" TRACK="3" TITLE="Album"></ALBUM></ENTRY>
<ENTRY TITLE="Zero"><LOCATION DIR="/:" FILE="b.mp3" VOLUME="HD"></LOCATION><ALBUM OF_TRACKS="0" TRACK="1"></ALBUM></ENTRY>
<ENTRY TITLE="None"><LOCATION DIR="/:" FILE="c.mp3" VOLUME="HD"></LOCATION><ALBUM TRACK="2"></ALBUM></ENTRY>
</COLLECTION>
<PLAYLISTS><NODE TYPE="FOLDER" NAME="$ROOT"><SUBNODES COUNT="0"></SUBNODES></NODE></PLAYLISTS>
</NML>
`), 0o644))
		c, err := traktor.ReadFile(t.Context(), path)
		require.NoError(t, err)
		var counts []int64
		for _, e := range c.Entries {
			counts = append(counts, e.TrackCount)
		}
		require.Equal(t, []int64{12, 0, 0}, counts)
	})

	t.Run("import", func(t *testing.T) {
		tests := []struct {
			count int64
			name  string
			want  *int64
		}{
			{count: 12, name: "total", want: new(int64(12))},
			{count: 0, name: "none"},
			{count: -1, name: "negative"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				lib, track := one(t, traktor.Entry{Title: "Third", TrackCount: tc.count, TrackNumber: 3})
				require.Equal(t, tc.want, track.TrackCount)
				require.Equal(t, tc.want, lib.CatalogTracks[0].TrackCount)
				require.Nil(t, track.DiscCount)
			})
		}
	})
}

// ! withFile imports a collection of the single entry e, whose file holds data.
func withFile(t *testing.T, e traktor.Entry, data []byte) (cdb.Library, traktor.Skipped) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.mp3"), data, 0o644))
	e.Location = traktor.Location{Dir: "/:", File: "a.mp3", Volume: "HD"}
	return toCDB(t, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
}

func fileData() trmd.Analysis {
	return trmd.Analysis{
		BPM: 120,
		Cues: []trmd.Cue{
			{HotCue: 0, Name: "AutoGrid", Repeats: -1, Start: 250.0004, Type: trmd.CueTypeGrid},
			{HotCue: 1, Len: 1000.0004, Name: "n.n.", Repeats: -1, Start: 1250.0004, Type: trmd.CueTypeLoop},
		},
		Key:      new(int64(21)),
		Playtime: 3,
		Version:  7,
	}
}

func TestFileAnalysis(t *testing.T) {
	mp3 := trmdtest.MP3(trmdtest.Encode(fileData()))
	t.Run("an entry with no analysis", func(t *testing.T) {
		lib, _ := withFile(t, traktor.Entry{Playtime: 2.5}, mp3)
		require.Len(t, lib.Analyses, 1)
		a := lib.Analyses[0]
		require.Equal(t, cdb.Analysis{Bpm100: new(int64(12000)), Key: new("8A"), Provider: new(traktor.FileProvider), Selected: 1, TrackUuid: lib.Tracks[0].Uuid, Uuid: a.Uuid}, a)
		src := new(traktor.FileProvider)
		require.Equal(t, []cdb.Cue{
			{AnalysisUuid: a.Uuid, Comment: new("AutoGrid"), CueIndex: 0, HotCue: new(int64(1)), Kind: new(traktor.CueHot), Source: src, TimeMs: new(int64(250))},
			{AnalysisUuid: a.Uuid, CueIndex: 1, HotCue: new(int64(2)), Kind: new(traktor.CueHot), LoopTimeMs: new(int64(2250)), Source: src, TimeMs: new(int64(1250))},
		}, lib.Cues)
		require.Len(t, lib.BeatGrids, 1)
		beats, err := cdb.DecodeBeats(lib.BeatGrids[0].BeatsJson)
		require.NoError(t, err)
		require.Equal(t, []cdb.Beat{{1, 12000, 250, 250000}, {2, 12000, 750, 750000}, {3, 12000, 1250, 1250000}, {4, 12000, 1750, 1750000}, {1, 12000, 2250, 2250000}}, beats,
			"the grid ends where the collection says the track does, which is finer than the file")
		require.Nil(t, lib.Tracks[0].Bpm100, "the track keeps what the collection says")
	})
	t.Run("an entry with no length", func(t *testing.T) {
		lib, _ := withFile(t, traktor.Entry{}, mp3)
		beats, err := cdb.DecodeBeats(lib.BeatGrids[0].BeatsJson)
		require.NoError(t, err)
		require.Len(t, beats, 6, "the grid ends at the length in the file")
	})
	same := traktor.Entry{BPM: 120, Cues: []traktor.Cue{
		{HotCue: 0, Name: "AutoGrid", Start: 250, Type: traktor.CueTypeGrid},
		{HotCue: 1, Len: 1000, Name: "n.n.", Start: 1250, Type: traktor.CueTypeLoop},
	}, MusicalKey: new(int64(21)), Playtime: 2.5}
	t.Run("the same analysis as the collection", func(t *testing.T) {
		lib, _ := withFile(t, same, mp3)
		require.Len(t, lib.Analyses, 1)
		require.Equal(t, traktor.Provider, *lib.Analyses[0].Provider)
		require.Len(t, lib.Cues, 2)
	})
	t.Run("the same analysis, with the key as text in the collection", func(t *testing.T) {
		data := fileData()
		data.Key = nil
		e := same
		e.Key, e.MusicalKey = "8A", nil
		lib, _ := withFile(t, e, trmdtest.MP3(trmdtest.Encode(data)))
		require.Len(t, lib.Analyses, 1)
		require.Equal(t, "8A", *lib.Analyses[0].Key)
	})
	t.Run("tempos", func(t *testing.T) {
		for name, c := range map[string]struct {
			analyses         int
			collection, file float64
		}{
			"0.002 apart":              {analyses: 2, collection: 120.0205, file: 120.0225},
			"a float32 and 6 decimals": {analyses: 1, collection: 120.0205, file: 120.0205},
			"apart in the 6th digit":   {analyses: 2, collection: 120.0001, file: 120.0049},
			"the same to 6 digits":     {analyses: 1, collection: 112.985001, file: 112.984955},
		} {
			t.Run(name, func(t *testing.T) {
				data := fileData()
				data.BPM = c.file
				e := same
				e.BPM = c.collection
				lib, _ := withFile(t, e, trmdtest.MP3(trmdtest.Encode(data)))
				require.Len(t, lib.Analyses, c.analyses)
			})
		}
	})
	t.Run("another analysis than the collection's", func(t *testing.T) {
		e := same
		e.Cues = append(slices.Clone(e.Cues), traktor.Cue{HotCue: -1, Name: "Drop", Start: 2000, Type: traktor.CueTypeCue})
		lib, _ := withFile(t, e, mp3)
		require.Len(t, lib.Analyses, 2)
		nml, file := lib.Analyses[0], lib.Analyses[1]
		require.Equal(t, traktor.Provider, *nml.Provider)
		require.Equal(t, int64(1), nml.Selected, "the collection wins")
		require.Equal(t, traktor.FileProvider, *file.Provider)
		require.Equal(t, int64(0), file.Selected)
		require.Len(t, lib.Cues, 5)
		require.Len(t, lib.BeatGrids, 2)
	})
	t.Run("selected", func(t *testing.T) {
		day := func(year int) time.Time { return time.Date(year, 3, 1, 0, 0, 0, 0, time.UTC) }
		with := func(change func(*trmd.Analysis)) trmd.Analysis {
			a := fileData()
			change(&a)
			return a
		}
		keyless, other := same, same
		keyless.MusicalKey = nil
		other.Cues = append(slices.Clone(other.Cues), traktor.Cue{HotCue: -1, Name: "Drop", Start: 2000, Type: traktor.CueTypeCue})
		on := func(e traktor.Entry, year int) traktor.Entry {
			e.Modified = day(year)
			return e
		}
		for name, c := range map[string]struct {
			entry    traktor.Entry
			file     trmd.Analysis
			keys     int
			pick     string
			provider string
		}{
			"both full, the collection's newer": {entry: on(other, 2022), file: with(func(a *trmd.Analysis) { a.Modified = day(2021) }), pick: traktor.PickCollection, provider: traktor.Provider},
			"both full, the file's newer":       {entry: on(other, 2020), file: with(func(a *trmd.Analysis) { a.Modified = day(2021) }), pick: traktor.PickNewer, provider: traktor.FileProvider},
			"both full, the same day":           {entry: on(other, 2021), file: with(func(a *trmd.Analysis) { a.Modified = day(2021) }), pick: traktor.PickCollection, provider: traktor.Provider},
			"both full, undated collection":     {entry: other, file: with(func(a *trmd.Analysis) { a.Modified = day(2021) }), pick: traktor.PickNewer, provider: traktor.FileProvider},
			"both full, undated file":           {entry: on(other, 2021), file: fileData(), pick: traktor.PickCollection, provider: traktor.Provider},
			"neither full, a tempo in both": {
				entry: traktor.Entry{BPM: 120, Playtime: 2.5}, file: with(func(a *trmd.Analysis) { a.Cues = a.Cues[1:] }), keys: 1, pick: traktor.PickCollection, provider: traktor.Provider,
			},
			"neither full, a tempo only in the file": {
				entry: traktor.Entry{MusicalKey: new(int64(21)), Playtime: 2.5}, file: with(func(a *trmd.Analysis) { a.Cues = a.Cues[1:] }), pick: traktor.PickTempo, provider: traktor.FileProvider,
			},
			"neither full, no tempo in either": {
				entry: traktor.Entry{MusicalKey: new(int64(21)), Playtime: 2.5}, file: with(func(a *trmd.Analysis) { a.BPM = 0 }), pick: traktor.PickCollection, provider: traktor.Provider,
			},
			"no grid in the file": {entry: keyless, file: with(func(a *trmd.Analysis) { a.Cues = a.Cues[1:] }), keys: 1, pick: traktor.PickCollection, provider: traktor.Provider},
			"only a key in the collection": {
				entry: traktor.Entry{MusicalKey: new(int64(21)), Playtime: 2.5}, file: with(func(a *trmd.Analysis) { a.Key = nil }), keys: 1, pick: traktor.PickFile, provider: traktor.FileProvider,
			},
			"only key text in the collection": {
				entry: traktor.Entry{Key: "8A", Playtime: 2.5}, file: with(func(a *trmd.Analysis) { a.Key = nil }), keys: 1, pick: traktor.PickFile, provider: traktor.FileProvider,
			},
		} {
			t.Run(name, func(t *testing.T) {
				lib, skipped := withFile(t, c.entry, trmdtest.MP3(trmdtest.Encode(c.file)))
				require.Len(t, lib.Analyses, 2)
				i := slices.IndexFunc(lib.Analyses, func(a cdb.Analysis) bool { return a.Selected == 1 })
				require.GreaterOrEqual(t, i, 0)
				require.Equal(t, c.provider, *lib.Analyses[i].Provider)
				require.Equal(t, "8A", *lib.Analyses[i].Key, "a selected analysis with no key takes the other's")
				require.Len(t, skipped.Picks[c.pick], 1)
				require.Len(t, skipped.Keys, c.keys)
			})
		}
	})
	t.Run("no tempo, cues or key in the file", func(t *testing.T) {
		e := same
		e.Key, e.MusicalKey = "8A", nil
		lib, skipped := withFile(t, e, trmdtest.MP3(trmdtest.Encode(trmd.Analysis{Playtime: 3, Version: 7})))
		require.Len(t, lib.Analyses, 1)
		require.Equal(t, traktor.Provider, *lib.Analyses[0].Provider)
		require.Empty(t, skipped.Keys)
		require.Empty(t, skipped.Picks, "Traktor data with nothing in it is no analysis to pick")
	})
	t.Run("only key text in the collection, nothing in the file", func(t *testing.T) {
		lib, skipped := withFile(t, traktor.Entry{Key: "8A", Title: "Song"}, trmdtest.MP3(trmdtest.Encode(trmd.Analysis{Playtime: 3, Version: 7})))
		require.Len(t, lib.Analyses, 1)
		require.Equal(t, traktor.Provider, *lib.Analyses[0].Provider)
		require.Empty(t, skipped.Picks, "the collection's analysis isn't counted as the same as an empty one")
	})
	t.Run("no Traktor data", func(t *testing.T) {
		untagged := []byte{0xFF, 0xFB, 0x90, 0x00}
		titled := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x0bTIT2\x00\x00\x00\x01\x00\x00\x03"), untagged...)
		for name, b := range map[string][]byte{"no ID3 tag": untagged, "no PRIV frame": titled} {
			t.Run(name, func(t *testing.T) {
				lib, skipped := withFile(t, traktor.Entry{}, b)
				require.Empty(t, lib.Analyses)
				require.Empty(t, skipped.Files)
			})
		}
	})
	t.Run("a file cut short in its ID3 tag", func(t *testing.T) {
		lib, skipped := withFile(t, traktor.Entry{}, trmdtest.MP3(nil)[:20])
		require.Empty(t, lib.Analyses)
		require.Len(t, skipped.Files, 1)
	})
	t.Run("damaged Traktor data", func(t *testing.T) {
		lib, skipped := withFile(t, traktor.Entry{BPM: 120, Title: "Song"}, trmdtest.MP3([]byte("DMRT\xff\xff\xff\xff\x00\x00\x00\x00")))
		require.Len(t, lib.Analyses, 1)
		require.Len(t, skipped.Files, 1)
		require.Equal(t, "Song", skipped.Files[0].Entry.Title)
	})
	t.Run("a missing file", func(t *testing.T) {
		root := t.TempDir()
		e := traktor.Entry{Location: traktor.Location{Dir: "/:", File: "gone.mp3", Volume: "HD"}}
		lib, skipped := toCDB(t, traktor.Collection{Entries: []traktor.Entry{e}}, traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root})
		require.Empty(t, lib.Analyses)
		require.Empty(t, skipped.Files)
	})
}

func TestFileAnalysisReport(t *testing.T) {
	t.Run("selected analyses", func(t *testing.T) {
		root := t.TempDir()
		data := fileData()
		data.Key = nil
		require.NoError(t, os.WriteFile(filepath.Join(root, "a.mp3"), trmdtest.MP3(trmdtest.Encode(data)), 0o644))
		nml := filepath.Join(root, "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<?xml version="1.0" encoding="UTF-8" standalone="no" ?>
<NML VERSION="19"><COLLECTION ENTRIES="1"><ENTRY TITLE="Song" ARTIST="Band"><LOCATION DIR="/:" FILE="a.mp3" VOLUME="HD"></LOCATION><TEMPO BPM="120"></TEMPO><MUSICAL_KEY VALUE="21"></MUSICAL_KEY></ENTRY></COLLECTION></NML>`), 0o644))
		_, report, err := traktor.Source{File: nml, Options: traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root}}.Read(t.Context())
		require.NoError(t, err)
		require.Empty(t, report.Skipped)
		song := []string{"Band - Song (" + filepath.Join(root, "a.mp3") + ")"}
		require.Equal(t, importer.Groups{
			{Items: song, Many: "from the files (no tempo or grid in the collection)", One: "from the file (no tempo or grid in the collection)"},
			{Items: song, Many: "keys taken from the other", One: "key taken from the other"},
		}, report.Analyses)
	})
	t.Run("a tempo only in the file", func(t *testing.T) {
		root := t.TempDir()
		data := fileData()
		data.Cues = data.Cues[1:]
		require.NoError(t, os.WriteFile(filepath.Join(root, "a.mp3"), trmdtest.MP3(trmdtest.Encode(data)), 0o644))
		nml := filepath.Join(root, "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<?xml version="1.0" encoding="UTF-8" standalone="no" ?>
<NML VERSION="19"><COLLECTION ENTRIES="1"><ENTRY TITLE="Song" ARTIST="Band"><LOCATION DIR="/:" FILE="a.mp3" VOLUME="HD"></LOCATION><MUSICAL_KEY VALUE="21"></MUSICAL_KEY></ENTRY></COLLECTION></NML>`), 0o644))
		_, report, err := traktor.Source{File: nml, Options: traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root}}.Read(t.Context())
		require.NoError(t, err)
		require.Equal(t, importer.Groups{
			{Items: []string{"Band - Song (" + filepath.Join(root, "a.mp3") + ")"}, Many: "from the files (no grid in either, a tempo only in the file)", One: "from the file (no grid in either, a tempo only in the file)"},
		}, report.Analyses)
	})
	t.Run("unreadable data", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "a.mp3"), trmdtest.MP3([]byte("DMRT")), 0o644))
		nml := filepath.Join(root, "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<?xml version="1.0" encoding="UTF-8" standalone="no" ?>
<NML VERSION="19"><COLLECTION ENTRIES="1"><ENTRY TITLE="Song" ARTIST="Band"><LOCATION DIR="/:" FILE="a.mp3" VOLUME="HD"></LOCATION></ENTRY></COLLECTION></NML>`), 0o644))
		_, report, err := traktor.Source{File: nml, Options: traktor.Options{Maps: []traktor.Map{{New: root, Old: "/"}}, Root: root}}.Read(t.Context())
		require.NoError(t, err)
		require.Len(t, report.Skipped, 1)
		require.Equal(t, "1 file with unreadable Traktor data", report.Skipped[0].String())
	})
}
