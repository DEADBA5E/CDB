package itunes_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/itunes"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

const fixture = "testdata/library.xml"

func read(t *testing.T) itunes.Library {
	t.Helper()
	l, err := itunes.ReadFile(t.Context(), fixture)
	require.NoError(t, err)
	return l
}

func song(id int64) itunes.Track {
	return itunes.Track{ID: id, Kind: "MPEG audio file", Location: fmt.Sprintf("file:///Users/dj/Music/iTunes%%20Media/%d.mp3", id), TrackType: "File"}
}

func library(tracks []itunes.Track, playlists ...itunes.Playlist) itunes.Library {
	return itunes.Library{MusicFolder: "file:///Users/dj/Music/iTunes%20Media/", Playlists: playlists, Tracks: tracks}
}

func save(t *testing.T, l itunes.Library) cdb.Library {
	t.Helper()
	lib, err := itunes.ToCDB(l)
	require.NoError(t, err)
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, cdb.Save(t.Context(), db, lib))
	return lib
}

func decode(t *testing.T, tracks, playlists string) itunes.Library {
	t.Helper()
	doc := `<plist version="1.0"><dict><key>Music Folder</key><string>file:///Users/dj/Music/iTunes%20Media/</string><key>Tracks</key><dict>` + tracks + `</dict><key>Playlists</key><array>` + playlists + `</array></dict></plist>`
	l, err := itunes.Read(t.Context(), strings.NewReader(doc))
	require.NoError(t, err)
	return l
}

type tree map[string]struct {
	entries int
	parent  string
}

func playlistTree(lib cdb.Library) tree {
	names := map[string]string{}
	for _, p := range lib.CatalogPlaylists {
		names[p.Uuid] = p.Name
	}
	out := tree{}
	for _, p := range lib.CatalogPlaylists {
		n := out[p.Name]
		if p.ParentUuid != nil {
			n.parent = names[*p.ParentUuid]
		}
		for _, e := range lib.CatalogPlaylistTracks {
			if e.PlaylistUuid == p.Uuid {
				n.entries++
			}
		}
		out[p.Name] = n
	}
	return out
}

func TestRead(t *testing.T) {
	l := read(t)
	t.Run("header", func(t *testing.T) {
		abs, err := filepath.Abs(fixture)
		require.NoError(t, err)
		require.Equal(t, abs, l.Path)
		require.Equal(t, "12.3.3.17", l.ApplicationVersion)
		require.Equal(t, time.Date(2016, 5, 2, 22, 25, 44, 0, time.UTC), l.Date)
		require.Equal(t, "BB59FC1E826B9422", l.PersistentID)
		require.Equal(t, "/Users/dj/Music", l.Root())
	})
	t.Run("tracks by id", func(t *testing.T) {
		var ids []int64
		for _, tr := range l.Tracks {
			ids = append(ids, tr.ID)
		}
		require.Equal(t, []int64{100, 200, 300, 301, 302, 303, 304, 305, 306, 400}, ids)
	})
	t.Run("track fields", func(t *testing.T) {
		require.Equal(t, itunes.Track{
			Album:        "Debut",
			AlbumArtist:  "The Band",
			Artist:       "The Band",
			BPM:          128,
			BitRate:      320,
			Comments:     "Warm up",
			Composer:     "Jane Doe",
			DateAdded:    time.Date(2006, 3, 9, 1, 40, 59, 0, time.UTC),
			DiscCount:    2,
			DiscNumber:   1,
			Genre:        "Darkwave",
			ID:           100,
			Kind:         "MPEG audio file",
			Location:     "file:///Users/dj/Music/iTunes%20Media/Music/The%20Band/Debut/01%20Opening%20%26%20Closing.mp3",
			Name:         "Opening & Closing",
			PersistentID: "0000000000000064",
			PlayCount:    124,
			Rating:       80,
			ReleaseDate:  time.Date(1993, 4, 12, 7, 0, 0, 0, time.UTC),
			SampleRate:   44100,
			Size:         8424701,
			TotalTime:    411600,
			TrackCount:   12,
			TrackNumber:  1,
			TrackType:    "File",
			Year:         1993,
		}, l.Tracks[0])
		require.True(t, l.Tracks[1].RatingComputed)
		require.True(t, l.Tracks[1].Disabled)
	})
	t.Run("playlists", func(t *testing.T) {
		require.Len(t, l.Playlists, 10)
		var builtIn []string
		for _, p := range l.Playlists {
			if p.BuiltIn {
				builtIn = append(builtIn, p.Name)
			}
		}
		require.Equal(t, []string{"Library", "Music", "Hidden", "Party Shuffle"}, builtIn)
		sets := l.Playlists[4]
		require.Equal(t, "Sets", sets.Name)
		require.True(t, sets.Folder)
		require.True(t, sets.Smart)
		require.True(t, l.Playlists[8].Smart)
		require.False(t, l.Playlists[5].Smart)
		require.Equal(t, []int64{300, 200, 302, 100, 200, 999}, l.Playlists[5].Items)
		require.Equal(t, "F000000000000001", l.Playlists[5].ParentPersistentID)
	})

	t.Run("paths", func(t *testing.T) {
		for _, tc := range []struct {
			file     string
			id       int64
			location string
			music    string
			name     string
			rel      string
		}{
			{file: "/Users/dj/Music/iTunes Media/Music/The Band/Debut/01 Opening & Closing.mp3", id: 100, name: "in music folder", rel: "iTunes Media/Music/The Band/Debut/01 Opening & Closing.mp3"},
			{file: "/Users/DJ/music/Unmanaged/02 Second Song.m4a", id: 200, name: "beside music folder in other case", rel: "Unmanaged/02 Second Song.m4a"},
			{id: 301, name: "url"},
			{file: "C:/Users/dj/a.wav", location: "file://localhost/C:/Users/dj/a.wav", name: "windows drive"},
			{file: "/Volumes/Old/dj/Music/iTunes Media/a.mp3", location: "file:///Volumes/Old/dj/Music/iTunes%20Media/a.mp3", name: "library folder moved", rel: "iTunes Media/a.mp3"},
			{file: "/Volumes/Music/Music/a.mp3", location: "file:///Volumes/Music/Music/a.mp3", name: "library folder name alone"},
			{file: "/A/Music/iTunes Media/Music/iTunes Media/a.mp3", location: "file:///A/Music/iTunes%20Media/Music/iTunes%20Media/a.mp3", name: "library folder name ambiguous"},
			{file: "/Volumes/Old/dj/Music/Unmanaged/b.mp3", location: "file:///Volumes/Old/dj/Music/Unmanaged/b.mp3", name: "library folder moved with its own top folder", rel: "Unmanaged/b.mp3"},
			{file: "/Users/dj/Music/iTunes Media/../../x.mp3", location: "file:///Users/dj/Music/iTunes%20Media/../../x.mp3", name: "escapes library folder"},
			{file: "/Users/dj/Music//iTunes Media/x.mp3", location: "file:///Users/dj/Music//iTunes%20Media/x.mp3", name: "doubled slash", rel: "iTunes Media/x.mp3"},
			{file: "/Users/dj/Music/iTunes Media/Fe\u0302te.mp3", location: "file:///Users/dj/Music/iTunes%20Media/Fe%CC%82te.mp3", name: "decomposed accent", rel: "iTunes Media/Fe\u0302te.mp3"},
			{file: "/Users/dj/M\u00fasica/iTunes Media/a.mp3", location: "file:///Users/dj/M%C3%BAsica/iTunes%20Media/a.mp3", music: "file:///Users/dj/Mu%CC%81sica/iTunes%20Media/", name: "music folder in other normal form", rel: "iTunes Media/a.mp3"},
			{file: "/Users/dj/Music/iTunes Media/100%%zz.mp3", location: "file:///Users/dj/Music/iTunes%20Media/100%25%zz.mp3", name: "bad percent escape", rel: "iTunes Media/100%%zz.mp3"},
			{file: "//server/share/Music/a.mp3", location: "file://server/share/Music/a.mp3", name: "network share"},
			{file: "/Volumes/Old/Music", location: "file:///Volumes/Old/Music", name: "library folder name as file"},
			{file: "/Volumes/Other/Elsewhere.wav", id: 400, name: "outside library folder"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tr := itunes.Track{Location: tc.location}
				if i := slices.IndexFunc(l.Tracks, func(tr itunes.Track) bool { return tr.ID == tc.id }); i >= 0 {
					tr = l.Tracks[i]
				}
				lib := l
				if tc.music != "" {
					lib.MusicFolder = tc.music
				}
				require.Equal(t, tc.file, tr.FilePath())
				require.Equal(t, tc.rel, lib.RelPath(tr))
			})
		}
	})
	t.Run("skip", func(t *testing.T) {
		for _, tc := range []struct {
			id   int64
			name string
			want string
		}{
			{id: 100, name: "audio"},
			{id: 200, name: "disabled audio"},
			{id: 300, name: "remote", want: itunes.SkipRemote},
			{id: 301, name: "url", want: itunes.SkipRemote},
			{id: 302, name: "video", want: itunes.SkipVideo},
			{id: 303, name: "podcast", want: itunes.SkipPodcast},
			{id: 304, name: "audiobook", want: itunes.SkipAudiobook},
			{id: 305, name: "app", want: itunes.SkipNotAudio},
			{id: 306, name: "itunes u", want: itunes.SkipITunesU},
			{id: 400, name: "wav outside library", want: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				i := slices.IndexFunc(l.Tracks, func(tr itunes.Track) bool { return tr.ID == tc.id })
				require.Equal(t, tc.want, l.Tracks[i].SkipReason())
			})
		}
	})
	t.Run("skip by kind and location", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			track itunes.Track
			want  string
		}{
			{name: "audio-only mp4", track: itunes.Track{Kind: "MPEG-4 audio file", Location: "file:///a/b.mp4", TrackType: "File"}},
			{name: "video mp4", track: itunes.Track{Kind: "MPEG-4 video file", Location: "file:///a/b.mp4", TrackType: "File"}, want: itunes.SkipVideo},
			{name: "no location", track: itunes.Track{Kind: "MPEG audio file", TrackType: "File"}, want: itunes.SkipNoLocation},
			{name: "web location", track: itunes.Track{Location: "http://a/b.mp3", TrackType: "File"}, want: itunes.SkipRemote},
			{name: "network share", track: itunes.Track{Kind: "MPEG audio file", Location: "file://server/share/b.mp3", TrackType: "File"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.want, tc.track.SkipReason())
			})
		}
	})
	t.Run("roots", func(t *testing.T) {
		for _, tc := range []struct {
			music string
			name  string
			root  string
		}{
			{music: "file:///Volumes/X/Lib/iTunes%20Media/", name: "library on a volume", root: "/Volumes/X/Lib"},
			{music: "file:///Volumes/X/iTunes%20Media/", name: "volume root"},
			{music: "file:///Volumes/iTunes%20Media/", name: "volumes folder"},
			{music: "file:///iTunes%20Media/", name: "filesystem root"},
			{music: "file://localhost/C:/iTunes/", name: "drive root"},
			{music: "file://server/share/iTunes%20Media/", name: "share root"},
			{music: "file://server/share/Lib/iTunes%20Media/", name: "library on a share", root: "//server/share/Lib"},
			{name: "no music folder"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.root, itunes.Library{MusicFolder: tc.music}.Root())
			})
		}
	})
	t.Run("audiobooks playlist", func(t *testing.T) {
		l := decode(t, `<key>1</key><dict><key>Track ID</key><integer>1</integer><key>Kind</key><string>Protected AAC audio file</string><key>Track Type</key><string>File</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/Book.m4p</string></dict>
			<key>2</key><dict><key>Track ID</key><integer>2</integer><key>Kind</key><string>Protected AAC audio file</string><key>Track Type</key><string>File</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/Song.m4p</string></dict>`,
			`<dict><key>Name</key><string>Audiobooks</string><key>Distinguished Kind</key><integer>5</integer><key>Playlist Items</key><array><dict><key>Track ID</key><integer>1</integer></dict></array></dict>`)
		require.Equal(t, itunes.SkipAudiobook, l.Tracks[0].SkipReason())
		require.Empty(t, l.Tracks[1].SkipReason())
	})
	t.Run("voice memos", func(t *testing.T) {
		l := decode(t, `<key>1</key><dict><key>Track ID</key><integer>1</integer><key>Kind</key><string>AAC audio file</string><key>Track Type</key><string>File</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/Voice%20Memos/a.m4a</string></dict>
			<key>2</key><dict><key>Track ID</key><integer>2</integer><key>Kind</key><string>AAC audio file</string><key>Genre</key><string>voice memo</string><key>Track Type</key><string>File</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/b.m4a</string></dict>
			<key>3</key><dict><key>Track ID</key><integer>3</integer><key>Kind</key><string>AAC audio file</string><key>Genre</key><string>Techno</string><key>Track Type</key><string>File</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/Song.m4a</string></dict>`,
			`<dict><key>Name</key><string>Voice Memos</string><key>Distinguished Kind</key><integer>17</integer><key>Playlist Items</key><array><dict><key>Track ID</key><integer>1</integer></dict></array></dict>`)
		require.Equal(t, itunes.SkipVoiceMemo, l.Tracks[0].SkipReason(), "listed in the Voice Memos playlist")
		require.Equal(t, itunes.SkipVoiceMemo, l.Tracks[1].SkipReason(), "tagged with the Voice Memo genre")
		require.Empty(t, l.Tracks[2].SkipReason())
	})
	t.Run("not a library", func(t *testing.T) {
		for _, doc := range []string{`<plist><dict/></plist>`, `<plist><dict><key>Tracks</key><array/></dict></plist>`, `<plist><array/></plist>`} {
			_, err := itunes.Read(t.Context(), strings.NewReader(doc))
			require.Error(t, err, doc)
		}
		l, err := itunes.Read(t.Context(), strings.NewReader(`<plist><dict><key>Tracks</key><dict/></dict></plist>`))
		require.NoError(t, err)
		require.Empty(t, l.Tracks)
	})
	t.Run("coerced values", func(t *testing.T) {
		l := decode(t, "<key>1</key><dict><key>Track ID</key><integer>1</integer><key>Name</key><string>a\x01b</string><key>Artist</key><string>c\xffd</string><key>Comments</key><string>e&#11;f</string><key>Year</key><integer></integer><key>Size</key><integer>99999999999999999999</integer><key>Date Added</key><date>2016-05-02T22:25:44</date></dict>", "")
		require.Equal(t, 6, l.Coerced)
		require.Equal(t, "a\uFFFDb", l.Tracks[0].Name)
		require.Equal(t, "c\uFFFDd", l.Tracks[0].Artist)
		require.Equal(t, "e\uFFFDf", l.Tracks[0].Comments)
		require.Zero(t, l.Tracks[0].Year)
		require.Zero(t, l.Tracks[0].Size)
		require.True(t, l.Tracks[0].DateAdded.IsZero())
	})
}

func TestToCDB(t *testing.T) {
	lib, err := itunes.ToCDB(read(t))
	require.NoError(t, err)
	catalog := lib.Catalogs[0]
	t.Run("catalog", func(t *testing.T) {
		require.Len(t, lib.Catalogs, 1)
		require.Equal(t, itunes.CatalogKind, catalog.Kind)
		require.Equal(t, "library", *catalog.Name)
		require.Contains(t, *catalog.SourceUri, "file:///")
	})

	ct, track := lib.CatalogTracks[0], lib.Tracks[0]
	t.Run("local audio only", func(t *testing.T) {
		require.Len(t, lib.CatalogTracks, 3)
		require.Len(t, lib.Tracks, 3)
	})
	t.Run("fields", func(t *testing.T) {
		require.Equal(t, track.Uuid, ct.TrackUuid)
		require.Equal(t, catalog.Uuid, ct.CatalogUuid)
		require.Equal(t, itunes.Provider, ct.Provider)
		require.Equal(t, "Opening & Closing", *ct.Title)
		require.Equal(t, "The Band", *ct.Artist)
		require.Equal(t, "The Band", *ct.AlbumArtist)
		require.Equal(t, "Debut", *ct.Album)
		require.Equal(t, "Jane Doe", *ct.Composer)
		require.Equal(t, "Darkwave", *ct.Genre)
		require.Equal(t, "Warm up", *ct.Comment)
		require.Equal(t, int64(12800), *ct.Bpm100)
		require.Equal(t, int64(80), *ct.Rating)
		require.Equal(t, int64(124), *ct.PlayCount)
		require.Equal(t, int64(1993), *ct.Year)
		require.Equal(t, int64(1), *ct.TrackNumber)
		require.Equal(t, int64(1), *ct.DiscNumber)
		require.Equal(t, int64(12), *ct.TrackCount)
		require.Equal(t, int64(2), *ct.DiscCount)
		require.Equal(t, ct.TrackCount, track.TrackCount)
		require.Equal(t, ct.DiscCount, track.DiscCount)
		require.Nil(t, lib.CatalogTracks[1].TrackCount, "a track without a count has none")
		require.Nil(t, lib.CatalogTracks[1].DiscCount)
		require.Equal(t, int64(412), *ct.Duration)
		require.Equal(t, int64(8424701), *ct.FileSize)
		require.Equal(t, int64(320), *ct.Bitrate)
		require.Equal(t, int64(44100), *ct.SampleRate)
		require.Equal(t, time.Date(2006, 3, 9, 1, 40, 59, 0, time.UTC), ct.AddedAt.UTC())
		require.Equal(t, time.Date(1993, 4, 12, 0, 0, 0, 0, time.UTC), ct.ReleasedAt.UTC(), "release dates are days")
		require.Equal(t, time.Date(2016, 5, 2, 22, 25, 44, 0, time.UTC), ct.ObservedAt.UTC())
		require.JSONEq(t, `{"persistent_id":"0000000000000064","track_id":100}`, *ct.ExternalIds)
		require.Equal(t, ct.Bpm100, track.Bpm100)
		require.Equal(t, ct.Rating, track.Rating)
	})
	t.Run("paths", func(t *testing.T) {
		require.Equal(t, "file:///Users/dj/Music/iTunes%20Media/Music/The%20Band/Debut/01%20Opening%20%26%20Closing.mp3", *ct.FileUri)
		require.Equal(t, "iTunes Media/Music/The Band/Debut/01 Opening & Closing.mp3", *ct.FilePath, "players open catalog tracks, so they get the relative path too")
		require.Equal(t, "01 Opening & Closing.mp3", *ct.FileName)
		require.Equal(t, "iTunes Media/Music/The Band/Debut/01 Opening & Closing.mp3", *track.FilePath)
		require.Equal(t, "01 Opening & Closing.mp3", *track.FileName)
		require.Equal(t, "Unmanaged/02 Second Song.m4a", *lib.Tracks[1].FilePath)
	})
	t.Run("outside library folder", func(t *testing.T) {
		require.Nil(t, lib.Tracks[2].FilePath)
		require.Nil(t, lib.Tracks[2].FileName)
		require.Equal(t, "/Volumes/Other/Elsewhere.wav", *lib.CatalogTracks[2].FilePath)
		require.Equal(t, "file:///Volumes/Other/Elsewhere.wav", *lib.CatalogTracks[2].FileUri)
	})
	t.Run("computed rating", func(t *testing.T) {
		require.Nil(t, lib.CatalogTracks[1].Rating)
		require.Equal(t, int64(179), *lib.CatalogTracks[1].Duration)
	})
	t.Run("artists and albums", func(t *testing.T) {
		var artists []string
		for _, a := range lib.Artists {
			artists = append(artists, *a.Name)
		}
		require.ElementsMatch(t, []string{"The Band", "Jane Doe", "Various"}, artists)
		require.Len(t, lib.Albums, 2)
		require.Equal(t, track.AlbumUuid, lib.Tracks[1].AlbumUuid)
		require.NotEqual(t, track.ArtistUuid, lib.Tracks[1].ArtistUuid)
	})

	type node struct {
		entries  []string
		kind     string
		parent   string
		position int64
	}
	names := map[string]string{}
	for _, p := range lib.CatalogPlaylists {
		names[p.Uuid] = p.Name
	}
	titles := map[string]string{}
	for _, ct := range lib.CatalogTracks {
		titles[ct.Uuid] = *ct.Title
	}
	got := map[string]node{}
	positions := map[string][]int64{}
	for _, p := range lib.CatalogPlaylists {
		n := node{kind: p.Kind, position: p.Position}
		if p.ParentUuid != nil {
			n.parent = names[*p.ParentUuid]
		}
		for _, e := range lib.CatalogPlaylistTracks {
			if e.PlaylistUuid == p.Uuid {
				n.entries = append(n.entries, titles[e.CatalogTrackUuid])
				positions[p.Name] = append(positions[p.Name], e.Position)
			}
		}
		got[p.Name] = n
	}
	t.Run("playlist tree", func(t *testing.T) {
		require.Equal(t, map[string]node{
			"Late":          {entries: []string{"Elsewhere"}, kind: "playlist", parent: "Night", position: 1},
			"Night":         {kind: "folder", parent: "Sets", position: 2},
			"Podcasts Only": {kind: "playlist", position: 2},
			"Sets":          {kind: "folder", position: 1},
			"Warm Up":       {entries: []string{"Second Song", "Opening & Closing", "Second Song"}, kind: "playlist", parent: "Sets", position: 1},
		}, got)
	})
	t.Run("entry positions", func(t *testing.T) {
		require.Equal(t, map[string][]int64{"Late": {1}, "Warm Up": {1, 2, 3}}, positions)
	})
	t.Run("parents first", func(t *testing.T) {
		seen := map[string]bool{}
		for _, p := range lib.CatalogPlaylists {
			if p.ParentUuid != nil {
				require.True(t, seen[*p.ParentUuid], p.Name)
			}
			seen[p.Uuid] = true
		}
	})

	t.Run("tracks without an id", func(t *testing.T) {
		const audio = `<key>Kind</key><string>MPEG audio file</string><key>Track Type</key><string>File</string>`
		l := decode(t, `<key>a</key><dict>`+audio+`<key>Name</key><string>no id</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/a.mp3</string></dict>
			<key>2</key><dict><key>Track ID</key><integer>2</integer>`+audio+`<key>Name</key><string>two</string><key>Location</key><string>file:///Users/dj/Music/iTunes%20Media/b.mp3</string></dict>`,
			`<dict><key>Name</key><string>Audiobooks</string><key>Distinguished Kind</key><integer>5</integer><key>Playlist Items</key><array><dict/></array></dict>
			<dict><key>Name</key><string>Set</string><key>Playlist Persistent ID</key><string>S</string><key>Playlist Items</key><array><dict/><dict><key>Track ID</key><integer>2</integer></dict><dict><key>Track ID</key><integer>0</integer></dict></array></dict>`)
		require.Empty(t, l.Tracks[0].SkipReason())
		lib := save(t, l)
		require.Len(t, lib.CatalogTracks, 2)
		require.Equal(t, tree{"Set": {entries: 1}}, playlistTree(lib))
		require.Equal(t, lib.CatalogTracks[1].Uuid, lib.CatalogPlaylistTracks[0].CatalogTrackUuid)
		require.Equal(t, "two", *lib.CatalogTracks[1].Title)
	})
}

func TestSkipped(t *testing.T) {
	s := read(t).Skipped()
	t.Run("tracks by reason", func(t *testing.T) {
		names := map[string][]string{}
		for reason, tracks := range s.Tracks {
			for _, tr := range tracks {
				names[reason] = append(names[reason], tr.Name)
			}
		}
		require.Equal(t, map[string][]string{
			itunes.SkipAudiobook: {"A Long Book"},
			itunes.SkipITunesU:   {"Lecture"},
			itunes.SkipNotAudio:  {"Some App"},
			itunes.SkipPodcast:   {"Episode 1"},
			itunes.SkipRemote:    {"Store Purchase", "Radio Stream"},
			itunes.SkipVideo:     {"Clip"},
		}, names)
	})
	t.Run("smart playlists", func(t *testing.T) {
		require.Len(t, s.SmartPlaylists, 1, "smart folders and built-in playlists don't count")
		require.Equal(t, "Top Rated", s.SmartPlaylists[0].Name)
	})
}

func TestPlaylistKeys(t *testing.T) {
	tracks := []itunes.Track{song(1), song(2)}
	t.Run("missing ids", func(t *testing.T) {
		lib := save(t, library(tracks,
			itunes.Playlist{Folder: true, Name: "folder"},
			itunes.Playlist{Items: []int64{1, 2}, Name: "a"},
			itunes.Playlist{Items: []int64{2}, Name: "b"},
		))
		require.Equal(t, tree{"a": {entries: 2}, "b": {entries: 1}, "folder": {}}, playlistTree(lib))
	})
	t.Run("repeated ids", func(t *testing.T) {
		lib := save(t, library(tracks,
			itunes.Playlist{Folder: true, ID: 7, Name: "folder 1", PersistentID: "F"},
			itunes.Playlist{Folder: true, ID: 7, Name: "folder 2", PersistentID: "F"},
			itunes.Playlist{Items: []int64{1}, Name: "child", ParentPersistentID: "F", PersistentID: "C"},
			itunes.Playlist{Items: []int64{1}, Name: "twin 1", PersistentID: "T"},
			itunes.Playlist{Items: []int64{2}, Name: "twin 2", PersistentID: "T"},
		))
		require.Equal(t, tree{"child": {entries: 1}, "folder 1": {}, "folder 2": {}, "twin 1": {entries: 1}, "twin 2": {entries: 1}}, playlistTree(lib))
	})
	t.Run("cycle", func(t *testing.T) {
		lib := save(t, library(tracks,
			itunes.Playlist{Folder: true, Name: "a", ParentPersistentID: "B", PersistentID: "A"},
			itunes.Playlist{Folder: true, Name: "b", ParentPersistentID: "A", PersistentID: "B"},
			itunes.Playlist{Items: []int64{1}, Name: "c", ParentPersistentID: "B", PersistentID: "C"},
			itunes.Playlist{Folder: true, Name: "self", ParentPersistentID: "S", PersistentID: "S"},
		))
		require.Equal(t, tree{"a": {}, "b": {parent: "a"}, "c": {entries: 1, parent: "b"}, "self": {}}, playlistTree(lib))
	})
}

func TestArtists(t *testing.T) {
	t.Run("case and normalization", func(t *testing.T) {
		tracks := []itunes.Track{song(1), song(2), song(3), song(4), song(5), song(6)}
		tracks[0].Artist, tracks[1].Artist = "Vive La F\u00eate", "Vive La Fe\u0302te"
		tracks[2].Artist, tracks[3].Artist = "SCOOTER", "Scooter"
		tracks[4].Album, tracks[4].AlbumArtist = "Hardcore/Softcore", "Designer Drugs"
		tracks[5].Album, tracks[5].AlbumArtist = "Hardcore/Softcore", "DESIGNER DRUGS"
		lib := save(t, library(tracks))
		var names []string
		for _, a := range lib.Artists {
			names = append(names, *a.Name)
		}
		require.Equal(t, []string{"Vive La F\u00eate", "SCOOTER", "Designer Drugs"}, names)
		require.Len(t, lib.Albums, 1)
		require.Equal(t, lib.Tracks[4].AlbumUuid, lib.Tracks[5].AlbumUuid)
		require.Equal(t, "DESIGNER DRUGS", *lib.CatalogTracks[5].AlbumArtist)
	})
}

func TestImport(t *testing.T) {
	t.Run("valid library", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "main.cdb"))
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })
		catalog, report, err := importer.Import(t.Context(), db, itunes.Source{File: fixture})
		require.NoError(t, err)
		require.Equal(t, importer.Groups{
			{Items: []string{"Episode 1 (/Users/dj/Music/iTunes Media/Podcasts/Episode 1.mp3)"}, Many: "podcasts", One: "podcast"},
		}, report.Skipped[:1])
		require.Len(t, report.Skipped, 7)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, lib.Catalogs, 2)
		require.Len(t, lib.CatalogTracks, 3)
		require.Len(t, lib.CatalogPlaylists, 5)
		require.Len(t, lib.CatalogPlaylistTracks, 4)
		require.True(t, strings.HasSuffix(*catalog.SourceUri, "/library.xml#BB59FC1E826B9422"), *catalog.SourceUri)
		for _, ct := range lib.CatalogTracks {
			require.Equal(t, catalog.Uuid, ct.CatalogUuid)
		}
	})
	t.Run("already imported", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "main.cdb")
		db, err := cdb.Open(t.Context(), file)
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })
		_, _, err = importer.Import(t.Context(), db, itunes.Source{File: fixture})
		require.NoError(t, err)
		_, _, err = importer.Import(t.Context(), db, itunes.Source{File: fixture})
		require.ErrorIs(t, err, importer.ErrImported)
		require.ErrorContains(t, err, "library.xml was already imported into ")
		require.ErrorContains(t, err, "main.cdb")
	})
	t.Run("copy or link of an imported library", func(t *testing.T) {
		data, err := os.ReadFile(fixture)
		require.NoError(t, err)
		abs, err := filepath.Abs(fixture)
		require.NoError(t, err)
		dir := t.TempDir()
		copied, linked := filepath.Join(dir, "copy.xml"), filepath.Join(dir, "link.xml")
		require.NoError(t, os.WriteFile(copied, data, 0o644))
		require.NoError(t, os.Symlink(abs, linked))
		db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "main.cdb"))
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })
		_, _, err = importer.Import(t.Context(), db, itunes.Source{File: fixture})
		require.NoError(t, err)
		for _, file := range []string{copied, linked} {
			_, _, err = importer.Import(t.Context(), db, itunes.Source{File: file})
			require.ErrorIs(t, err, importer.ErrImported, file)
		}
		var catalogs int
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM catalogs").Scan(&catalogs))
		require.Equal(t, 2, catalogs)
	})
	t.Run("library with other tracks", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "main.cdb"))
		require.NoError(t, err)
		t.Cleanup(func() { db.Close() })
		other, err := itunes.ToCDB(library([]itunes.Track{song(1)}))
		require.NoError(t, err)
		require.NoError(t, cdb.Save(t.Context(), db, other))
		_, _, err = importer.Import(t.Context(), db, itunes.Source{File: fixture})
		require.ErrorIs(t, err, importer.ErrHasTracks)
		require.ErrorContains(t, err, "main.cdb already has tracks from another source")
		require.ErrorContains(t, err, "library.xml into a new library")
		var tracks int
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM tracks").Scan(&tracks))
		require.Equal(t, 1, tracks)
	})
	t.Run("windows source", func(t *testing.T) {
		lib, err := itunes.ToCDB(itunes.Library{Path: "C:/Users/dj/Music/iTunes/iTunes Library.xml"})
		require.NoError(t, err)
		require.Equal(t, "file:///C:/Users/dj/Music/iTunes/iTunes%20Library.xml", *lib.Catalogs[0].SourceUri)
	})

}
