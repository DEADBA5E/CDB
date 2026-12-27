package folder_test

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB/folder"
	"github.com/DEADBA5E/CDB/internal/v1test"
	v1 "github.com/DEADBA5E/CDB/v1"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"
	"github.com/tommyo123/mtag"
	"github.com/tommyo123/mtag/id3v2"
)

func writeFLAC(t *testing.T, path string, tags map[string][]string) {
	t.Helper()
	const rate, seconds = 44100, 2
	b := append([]byte("fLaC"), 0x80, 0, 0, 34)
	info := make([]byte, 34)
	binary.BigEndian.PutUint16(info[0:], 4096)
	binary.BigEndian.PutUint16(info[2:], 4096)
	binary.BigEndian.PutUint64(info[10:], rate<<44|1<<41|15<<36|rate*seconds)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, append(b, info...), 0o644))
	f, err := mtag.Open(path)
	require.NoError(t, err)
	defer f.Close()
	for k, v := range tags {
		f.SetCustomValues(k, v...)
	}
	f.SetCoverArt("image/png", []byte("cover"))
	require.NoError(t, f.Save())
}

func setMD5(t *testing.T, path string, v byte) {
	t.Helper()
	st, err := os.Stat(path)
	require.NoError(t, err)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	copy(b[26:42], bytes.Repeat([]byte{v}, 16))
	require.NoError(t, os.WriteFile(path, b, 0o644))
	require.NoError(t, os.Chtimes(path, st.ModTime(), st.ModTime()))
}

func setCover(t *testing.T, path string, side int) {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, side, side)), nil))
	f, err := mtag.Open(path)
	require.NoError(t, err)
	f.SetCoverArt("image/jpeg", b.Bytes())
	require.NoError(t, errors.Join(f.Save(), f.Close(), os.Chtimes(path, time.Time{}, time.Now())))
}

func writeMP3(t *testing.T, path string, frames map[string]string) {
	t.Helper()
	tag := id3v2.NewTag(4)
	for id, v := range frames {
		tag.SetText(id, v)
	}
	b, err := tag.Encode(0)
	require.NoError(t, err)
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	require.NoError(t, os.WriteFile(path, append(b, bytes.Repeat(frame, 80)...), 0o644))
}

func writeM4A(t *testing.T, path string, track, tracks, disc, discs uint16) {
	t.Helper()
	box := func(kind string, payload ...[]byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, 0)
		b = append(b, kind...)
		for _, p := range payload {
			b = append(b, p...)
		}
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		return b
	}
	pair := func(kind string, a, b uint16, pad int) []byte {
		v := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(make([]byte, 10), a), b)
		return box(kind, box("data", v, make([]byte, pad)))
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], 2000)
	hdlr := box("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	meta := box("meta", make([]byte, 4), hdlr, box("ilst", pair("trkn", track, tracks, 2), pair("disk", disc, discs, 0)))
	file := slices.Concat(box("ftyp", []byte("M4A \x00\x00\x00\x00M4A mp42isom")), box("moov", box("mvhd", mvhd), box("udta", meta)), box("mdat", make([]byte, 16)))
	require.NoError(t, os.WriteFile(path, file, 0o644))
}

func fixture(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "Music")
	one := map[string][]string{
		"ALBUM": {"Album"}, "ALBUMARTIST": {"Various"}, "ARTIST": {"A", "B"}, "BPM": {"126"}, "DATE": {"2024-08-19"},
		"INITIALKEY": {"11A"}, "ISRC": {"BEV772100015"}, "TITLE": {"One"}, "URL": {"https://example.com/1"},
	}
	writeFLAC(t, filepath.Join(root, "X", "1. One.flac"), one)
	writeFLAC(t, filepath.Join(root, "Y", "2. One.flac"), one)
	writeFLAC(t, filepath.Join(root, "Y", "1. Two.flac"), nil)
	require.NoError(t, os.WriteFile(filepath.Join(root, "X", "_X.m3u"), []byte("\ufeff#EXTM3U\n1. One.flac\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "Y", "Set.m3u8"), []byte("2. One.flac\r\n1. Two.flac\r\n2. One.flac\r\n"), 0o644))
	return root
}

func TestImport(t *testing.T) {
	root := fixture(t)
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	defer db.Close()
	_, err = folder.Sync(t.Context(), db, root)
	require.NoError(t, err)
	lib, err := cdb.Load(t.Context(), db)
	require.NoError(t, err)

	t.Run("tags", func(t *testing.T) {
		ct := lib.CatalogTracks[0]
		require.Equal(t, "One", *ct.Title)
		require.Equal(t, "A, B", *ct.Artist)
		require.Equal(t, "Various", *ct.AlbumArtist)
		require.Equal(t, int64(12600), *ct.Bpm100)
		require.Equal(t, "11A", *ct.Key)
		require.Equal(t, "BEV772100015", *ct.Isrc)
		require.Equal(t, "2024-08-19", ct.ReleasedAt.Format("2006-01-02"))
		require.Equal(t, int64(2), *ct.Duration)
		require.Equal(t, int64(44100), *ct.SampleRate)
		require.Equal(t, "X/1. One.flac", *ct.FilePath)
		require.JSONEq(t, `{"url":"https://example.com/1"}`, *ct.ExternalIds)
	})

	t.Run("untagged", func(t *testing.T) {
		require.Equal(t, "1. Two", *lib.CatalogTracks[1].Title)
		require.Nil(t, lib.CatalogTracks[1].Artist)
	})

	t.Run("shared source", func(t *testing.T) {
		require.Len(t, lib.CatalogTracks, 3)
		require.Len(t, lib.Tracks, 2)
		require.Len(t, lib.ArtworkFiles, 2)
		require.Equal(t, lib.CatalogTracks[0].TrackUuid, lib.CatalogTracks[2].TrackUuid)
	})

	t.Run("playlists", func(t *testing.T) {
		titles := map[string]string{}
		for _, ct := range lib.CatalogTracks {
			titles[ct.Uuid] = *ct.Title
		}
		got := map[string][]string{}
		for _, p := range lib.CatalogPlaylists {
			for _, e := range lib.CatalogPlaylistTracks {
				if e.PlaylistUuid == p.Uuid {
					got[p.Name] = append(got[p.Name], titles[e.CatalogTrackUuid])
				}
			}
		}
		require.Equal(t, map[string][]string{"Set": {"One", "1. Two", "One"}, "X": {"One"}}, got)
	})

	t.Run("twice", func(t *testing.T) {
		c, err := folder.Sync(t.Context(), db, root)
		require.NoError(t, err)
		require.False(t, c.Any())
		require.Equal(t, 3, c.Unchanged)
	})
}

func TestRead(t *testing.T) {
	t.Run("mp3", func(t *testing.T) {
		root := t.TempDir()
		writeMP3(t, filepath.Join(root, "a.mp3"), map[string]string{"TBPM": "128", "TDRC": "2024-08-19", "TIT2": "One", "TKEY": "F#m", "TSRC": "BEV772100015"})
		lib, err := folder.Read(t.Context(), root)
		require.NoError(t, err)
		ct := lib.CatalogTracks[0]
		require.Equal(t, "One", *ct.Title)
		require.Equal(t, int64(12800), *ct.Bpm100)
		require.Equal(t, "11A", *ct.Key)
		require.Equal(t, "BEV772100015", *ct.Isrc)
		require.Equal(t, "2024-08-19", ct.ReleasedAt.Format("2006-01-02"))
	})

	t.Run("totals", func(t *testing.T) {
		tests := []struct {
			discs, tracks *int64
			name          string
			write         func(t *testing.T, path string)
		}{
			{discs: new(int64(2)), name: "id3v2", tracks: new(int64(12)), write: func(t *testing.T, path string) {
				writeMP3(t, path+".mp3", map[string]string{"TPOS": "1/2", "TRCK": "3/12"})
			}},
			{name: "id3v2 without totals", write: func(t *testing.T, path string) {
				writeMP3(t, path+".mp3", map[string]string{"TPOS": "1", "TRCK": "3"})
			}},
			{name: "id3v2 zero totals", write: func(t *testing.T, path string) {
				writeMP3(t, path+".mp3", map[string]string{"TPOS": "1/0", "TRCK": "3/0"})
			}},
			{discs: new(int64(1)), name: "id3v2 totals below their numbers", tracks: new(int64(4)), write: func(t *testing.T, path string) {
				writeMP3(t, path+".mp3", map[string]string{"TPOS": "2/1", "TRCK": "9/4"})
			}},
			{discs: new(int64(2)), name: "vorbis", tracks: new(int64(12)), write: func(t *testing.T, path string) {
				writeFLAC(t, path+".flac", map[string][]string{"DISCNUMBER": {"1"}, "DISCTOTAL": {"2"}, "TRACKNUMBER": {"3"}, "TRACKTOTAL": {"12"}})
			}},
			{discs: new(int64(2)), name: "vorbis total names", tracks: new(int64(12)), write: func(t *testing.T, path string) {
				writeFLAC(t, path+".flac", map[string][]string{"DISCNUMBER": {"1"}, "TOTALDISCS": {"2"}, "TOTALTRACKS": {"12"}, "TRACKNUMBER": {"3"}})
			}},
			{discs: new(int64(2)), name: "mp4", tracks: new(int64(12)), write: func(t *testing.T, path string) {
				writeM4A(t, path+".m4a", 3, 12, 1, 2)
			}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				tc.write(t, filepath.Join(root, "a"))
				lib, err := folder.Read(t.Context(), root)
				require.NoError(t, err)
				ct, track := lib.CatalogTracks[0], lib.Tracks[0]
				require.Equal(t, []*int64{tc.tracks, tc.discs}, []*int64{ct.TrackCount, ct.DiscCount})
				require.Equal(t, []*int64{tc.tracks, tc.discs}, []*int64{track.TrackCount, track.DiscCount})
			})
		}
	})

	t.Run("symlinked root", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(fixture(t), link))
		lib, err := folder.Read(t.Context(), link)
		require.NoError(t, err)
		require.Len(t, lib.CatalogTracks, 3)
	})

	t.Run("not a directory", func(t *testing.T) {
		_, err := folder.Read(t.Context(), filepath.Join(fixture(t), "X", "1. One.flac"))
		require.ErrorContains(t, err, "not a directory")
	})

	t.Run("linked entry", func(t *testing.T) {
		root := fixture(t)
		require.NoError(t, os.Symlink(filepath.Join(root, "X", "1. One.flac"), filepath.Join(root, "alias.flac")))
		require.NoError(t, os.WriteFile(filepath.Join(root, "all.m3u"), []byte("alias.flac\n"), 0o644))
		lib, err := folder.Read(t.Context(), root)
		require.NoError(t, err)
		require.Len(t, lib.CatalogPlaylistTracks, 5)
	})

	t.Run("generic url", func(t *testing.T) {
		root := t.TempDir()
		for _, title := range []string{"One", "Two"} {
			writeFLAC(t, filepath.Join(root, title+".flac"), map[string][]string{"ALBUM": {"Hits"}, "TITLE": {title}, "URL": {"https://example.com"}})
		}
		lib, err := folder.Read(t.Context(), root)
		require.NoError(t, err)
		require.Len(t, lib.Tracks, 2)
		require.Len(t, lib.Albums, 1)
	})

	t.Run("missing entry", func(t *testing.T) {
		root := fixture(t)
		require.NoError(t, os.WriteFile(filepath.Join(root, "bad.m3u8"), []byte("gone.flac\n"), 0o644))
		_, err := folder.Read(t.Context(), root)
		require.ErrorContains(t, err, "gone.flac")
	})
}

type synced struct {
	db   *sql.DB
	root string
	t    *testing.T
}

func newSynced(t *testing.T) synced {
	t.Helper()
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	s := synced{db: db, root: fixture(t), t: t}
	require.Equal(t, 3, s.sync().Added)
	return s
}

func (s synced) sync() folder.Changes {
	s.t.Helper()
	c, err := folder.Sync(s.t.Context(), s.db, s.root)
	require.NoError(s.t, err)
	return c
}

func (s synced) load() cdb.Library {
	s.t.Helper()
	lib, err := cdb.Load(s.t.Context(), s.db)
	require.NoError(s.t, err)
	return lib
}

func (s synced) path(name string) string { return filepath.Join(s.root, filepath.FromSlash(name)) }

func (s synced) track(title string) cdb.Track {
	s.t.Helper()
	for _, tr := range s.load().Tracks {
		if *tr.Title == title {
			return tr
		}
	}
	s.t.Fatalf("no track %q", title)
	return cdb.Track{}
}

func TestSync(t *testing.T) {
	t.Run("added", func(t *testing.T) {
		s := newSynced(t)
		before := s.load()
		writeFLAC(t, s.path("Y/3. Three.flac"), map[string][]string{"ALBUM": {"Album"}, "ALBUMARTIST": {"Various"}, "ARTIST": {"A, B"}, "TITLE": {"Three"}})
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("3. Three.flac\n2. One.flac\n"), 0o644))
		c := s.sync()
		require.Equal(t, []int{1, 3, 1}, []int{c.Added, c.Unchanged, c.Playlists})
		after := s.load()
		require.Equal(t, before.CatalogTracks, after.CatalogTracks[:3])
		require.Equal(t, before.CatalogPlaylists[1].Uuid, after.CatalogPlaylists[1].Uuid)
		require.Len(t, after.CatalogPlaylistTracks, 3)
		require.Len(t, after.Albums, 1)
	})

	t.Run("renumbered", func(t *testing.T) {
		s := newSynced(t)
		two := s.track("1. Two")
		require.NoError(t, os.Rename(s.path("Y/2. One.flac"), s.path("Y/3. One.flac")))
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("Y/2. Two.flac")))
		writeFLAC(t, s.path("Y/1. Zero.flac"), map[string][]string{"TITLE": {"Zero"}, "URL": {"https://example.com/0"}})
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("1. Zero.flac\n2. Two.flac\n3. One.flac\n"), 0o644))
		observed := s.load().CatalogTracks[1].ObservedAt
		c := s.sync()
		require.Equal(t, []int{1, 2, 0}, []int{c.Added, c.Moved, c.Missing})
		require.Equal(t, two.Uuid, s.track("2. Two").Uuid)
		require.Equal(t, observed, s.load().CatalogTracks[1].ObservedAt)
	})

	t.Run("replaced at the same path", func(t *testing.T) {
		s := newSynced(t)
		one := s.track("One")
		writeFLAC(t, s.path("X/1. One.flac"), map[string][]string{"TITLE": {"Other"}, "URL": {"https://example.com/other"}})
		c := s.sync()
		require.Equal(t, []int{1, 1}, []int{c.Added, c.Missing})
		require.Equal(t, "Y/2. One.flac", *s.track("One").FilePath)
		require.Equal(t, one.Uuid, s.track("One").Uuid)
		require.Equal(t, "X/1. One.flac", *s.track("Other").FilePath)
	})

	t.Run("retagged", func(t *testing.T) {
		s := newSynced(t)
		_, err := s.db.ExecContext(t.Context(), "UPDATE tracks SET bpm_100=12345, comment='mine', disc_count=3 WHERE title='One'")
		require.NoError(t, err)
		before := s.load()
		time.Sleep(2 * time.Millisecond)
		writeFLAC(t, s.path("X/1. One.flac"), map[string][]string{"ARTIST": {"C"}, "BPM": {"130"}, "DISCTOTAL": {"2"}, "GENRE": {"House"}, "TITLE": {"Uno"}, "TRACKNUMBER": {"1"}, "TRACKTOTAL": {"9"}, "URL": {"https://example.com/1"}})
		require.Equal(t, 1, s.sync().Changed)
		one := s.track("Uno")
		require.Equal(t, before.CatalogTracks[0].TrackUuid, one.Uuid)
		require.Equal(t, []any{int64(12345), "mine", "House", int64(9), int64(3)}, []any{*one.Bpm100, *one.Comment, *one.Genre, *one.TrackCount, *one.DiscCount})
		after := s.load()
		require.True(t, after.CatalogTracks[0].ObservedAt.After(before.CatalogTracks[0].ObservedAt.Time))
		require.Equal(t, *one.ArtistUuid, after.Artists[len(after.Artists)-1].Uuid)
		require.Len(t, after.ArtworkFiles, 2)
	})

	t.Run("missing and back", func(t *testing.T) {
		s := newSynced(t)
		two := s.path("Y/1. Two.flac")
		require.NoError(t, os.Rename(two, s.path("away")))
		c := s.sync()
		require.Equal(t, []int{1, 0}, []int{c.Missing, c.Playlists})
		lib := s.load()
		require.Nil(t, lib.CatalogTracks[1].FileUri)
		require.Equal(t, "Y/1. Two.flac", *s.track("1. Two").FilePath)
		require.False(t, s.sync().Any())
		require.NoError(t, os.Rename(s.path("away"), two))
		require.Equal(t, 1, s.sync().Added)
		require.NotNil(t, s.load().CatalogTracks[1].FileUri)
		require.Len(t, s.load().Tracks, 2)
	})

	t.Run("moved root", func(t *testing.T) {
		s := newSynced(t)
		moved := s.root + " 2"
		require.NoError(t, os.Rename(s.root, moved))
		s.root = moved
		require.Equal(t, 3, s.sync().Moved)
		lib := s.load()
		require.Len(t, lib.Catalogs, 2)
		require.Len(t, lib.CatalogPlaylists, 2)
	})

	t.Run("root behind a symlink", func(t *testing.T) {
		s := newSynced(t)
		moved := s.root + " 2"
		require.NoError(t, os.Rename(s.root, moved))
		require.NoError(t, os.Symlink(moved, s.root))
		require.Zero(t, s.sync().Added)
		require.Len(t, s.load().Catalogs, 2)
		s.root = moved
		require.Zero(t, s.sync().Added)
		require.Len(t, s.load().Catalogs, 2)
	})

	t.Run("moved from an unreadable place", func(t *testing.T) {
		s := newSynced(t)
		private := t.TempDir()
		_, err := s.db.ExecContext(t.Context(), "UPDATE catalogs SET source_uri=? WHERE kind='folder'", "file://"+filepath.ToSlash(filepath.Join(private, "Music")))
		require.NoError(t, err)
		require.NoError(t, os.Chmod(private, 0))
		t.Cleanup(func() { _ = os.Chmod(private, 0o700) })
		require.Zero(t, s.sync().Added)
		require.Len(t, s.load().Catalogs, 2)
	})

	t.Run("root in another spelling", func(t *testing.T) {
		s := newSynced(t)
		upper := filepath.Join(filepath.Dir(s.root), strings.ToUpper(filepath.Base(s.root)))
		if _, err := os.Stat(upper); upper == s.root || err != nil {
			t.Skip("needs a folder whose name can be spelled another way")
		}
		s.root = upper
		require.Zero(t, s.sync().Added)
		require.Len(t, s.load().Catalogs, 2)
	})

	t.Run("moved root beside an empty one", func(t *testing.T) {
		s := newSynced(t)
		empty := t.TempDir()
		_, err := folder.Sync(t.Context(), s.db, empty)
		require.NoError(t, err)
		require.NoError(t, os.Remove(empty))
		moved := s.root + " 2"
		require.NoError(t, os.Rename(s.root, moved))
		s.root = moved
		c := s.sync()
		require.Equal(t, []int{0, 3}, []int{c.Added, c.Moved})
		require.Len(t, s.load().Catalogs, 3)
	})

	t.Run("moved empty root", func(t *testing.T) {
		s := newSynced(t)
		empty, moved := t.TempDir(), t.TempDir()
		_, err := folder.Sync(t.Context(), s.db, empty)
		require.NoError(t, err)
		require.NoError(t, os.Remove(empty))
		_, err = folder.Sync(t.Context(), s.db, moved)
		require.NoError(t, err)
		require.Len(t, s.load().Catalogs, 3)
	})

	t.Run("unrelated folder", func(t *testing.T) {
		s := newSynced(t)
		before := s.load()
		require.NoError(t, os.Rename(s.root, s.root+" unplugged"))
		other := t.TempDir()
		writeFLAC(t, filepath.Join(other, "Y", "1. Two.flac"), map[string][]string{"TITLE": {"Else"}})
		require.NoError(t, os.WriteFile(filepath.Join(other, "Set.m3u"), []byte("Y/1. Two.flac\n"), 0o644))
		c, err := folder.Sync(t.Context(), s.db, other)
		require.NoError(t, err)
		require.Equal(t, []int{1, 0}, []int{c.Added, c.Missing})
		after := s.load()
		require.Equal(t, before.CatalogTracks, after.CatalogTracks[:3])
		require.Equal(t, before.Tracks, after.Tracks[:2])
		require.Equal(t, before.CatalogPlaylistTracks, after.CatalogPlaylistTracks[:4])
		require.Len(t, after.Tracks, 3)
	})

	t.Run("renamed playlist", func(t *testing.T) {
		s := newSynced(t)
		before := s.load()
		require.NoError(t, os.Rename(s.path("Y/Set.m3u8"), s.path("Y/Night.m3u8")))
		require.Equal(t, 1, s.sync().Playlists)
		after := s.load()
		require.Len(t, after.CatalogPlaylists, 2)
		require.Equal(t, before.CatalogPlaylists[1].Uuid, after.CatalogPlaylists[1].Uuid)
		require.Equal(t, before.CatalogPlaylistTracks, after.CatalogPlaylistTracks)
		require.Equal(t, "Y/Night.m3u8", *after.CatalogPlaylists[1].FilePath)
		require.Equal(t, "Night", after.CatalogPlaylists[1].Name)
		require.NoError(t, os.Remove(s.path("Y/Night.m3u8")))
		require.False(t, s.sync().Any())
		require.Len(t, s.load().CatalogPlaylists, 2)
	})

	t.Run("same-named playlists", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.WriteFile(s.path("X/Set.m3u"), []byte("1. One.flac\n"), 0o644))
		s.sync()
		before := s.load()
		require.NoError(t, os.Remove(s.path("X/Set.m3u")))
		require.False(t, s.sync().Any())
		require.Equal(t, before.CatalogPlaylistTracks, s.load().CatalogPlaylistTracks)
	})

	t.Run("moved but still listed", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("Two.flac")))
		before := s.load()
		for range 3 {
			s.sync()
			require.Equal(t, before.CatalogPlaylistTracks, s.load().CatalogPlaylistTracks)
		}
	})

	t.Run("other artwork", func(t *testing.T) {
		s := newSynced(t)
		one := s.track("One")
		_, err := s.db.ExecContext(t.Context(), "INSERT INTO artwork_files (data, file_index, provider, track_uuid) VALUES (x'00', 1, 'rekordbox', ?)", one.Uuid)
		require.NoError(t, err)
		writeFLAC(t, s.path("X/1. One.flac"), map[string][]string{"TITLE": {"Uno"}, "URL": {"https://example.com/1"}})
		s.sync()
		require.Len(t, s.load().ArtworkFiles, 3)
	})

	t.Run("edited path", func(t *testing.T) {
		s := newSynced(t)
		_, err := s.db.ExecContext(t.Context(), "UPDATE tracks SET file_path='mine.flac' WHERE title='One'")
		require.NoError(t, err)
		writeFLAC(t, s.path("new.flac"), map[string][]string{"TITLE": {"New"}})
		s.sync()
		require.Equal(t, "mine.flac", *s.track("One").FilePath)
	})

	t.Run("another song without a url", func(t *testing.T) {
		s := newSynced(t)
		_, err := s.db.ExecContext(t.Context(), "UPDATE catalog_tracks SET duration=300 WHERE title='1. Two'")
		require.NoError(t, err)
		writeFLAC(t, s.path("Y/1. Two.flac"), map[string][]string{"TITLE": {"Else"}})
		c := s.sync()
		require.Equal(t, []int{1, 1}, []int{c.Added, c.Missing})
	})

	t.Run("album with one url renumbered", func(t *testing.T) {
		s := newSynced(t)
		song := func(name, title string) {
			writeFLAC(t, s.path("Z/"+name), map[string][]string{"TITLE": {title}, "URL": {"https://example.com"}})
		}
		song("1.flac", "Red")
		song("2.flac", "Blue")
		s.sync()
		red, blue := s.track("Red"), s.track("Blue")
		time.Sleep(2 * time.Millisecond)
		song("1.flac", "Green")
		song("2.flac", "Red")
		song("3.flac", "Blue")
		c := s.sync()
		require.Equal(t, []int{1, 2, 0}, []int{c.Added, c.Changed, c.Missing})
		require.Equal(t, []string{red.Uuid, blue.Uuid}, []string{s.track("Red").Uuid, s.track("Blue").Uuid})
	})

	t.Run("new url", func(t *testing.T) {
		s := newSynced(t)
		before := s.load()
		for _, tags := range []map[string][]string{
			{"TITLE": {"1. Two"}, "URL": {"https://example.com/2"}},
			{"TITLE": {"1. Two"}, "URL": {"https://example.com/two"}},
			{"TITLE": {"1. Two"}},
		} {
			writeFLAC(t, s.path("Y/1. Two.flac"), tags)
			c := s.sync()
			require.Equal(t, []int{0, 1, 0}, []int{c.Added, c.Changed, c.Missing})
			require.Equal(t, before.CatalogTracks[1].TrackUuid, s.load().CatalogTracks[1].TrackUuid)
		}
	})

	t.Run("unreadable", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.WriteFile(s.path("Y/1. Two.flac"), []byte("junk"), 0o644))
		require.NoError(t, os.WriteFile(s.path("X/_X.m3u"), []byte("1. One.flac\ngone.flac\n"), 0o644))
		c := s.sync()
		require.Len(t, c.Skipped, 2)
		require.Zero(t, c.Missing)
	})

	t.Run("other source", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		require.NoError(t, cdb.Save(t.Context(), db, cdb.Library{Tracks: []cdb.Track{{FilePath: new("Y/1. Two.flac"), Uuid: cdb.NewUUID()}}}))
		_, err = folder.Sync(t.Context(), db, fixture(t))
		require.NoError(t, err)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, lib.Tracks, 2)
	})

	t.Run("copy deleted and the other retagged", func(t *testing.T) {
		s := newSynced(t)
		one := s.track("One")
		time.Sleep(2 * time.Millisecond)
		require.NoError(t, os.Remove(s.path("X/1. One.flac")))
		retag := func(title, genre string) {
			writeFLAC(t, s.path("Y/2. One.flac"), map[string][]string{"GENRE": {genre}, "TITLE": {title}, "URL": {"https://example.com/1"}})
		}
		retag("Uno", "House")
		s.sync()
		uno := s.track("Uno")
		require.Equal(t, []string{one.Uuid, "House", "Y/2. One.flac"}, []string{uno.Uuid, *uno.Genre, *uno.FilePath})
		require.Equal(t, one.AddedAt, uno.AddedAt)
		time.Sleep(2 * time.Millisecond)
		retag("Eins", "Techno")
		s.sync()
		require.Equal(t, "Techno", *s.track("Eins").Genre)
	})

	t.Run("path taken and back retagged", func(t *testing.T) {
		s := newSynced(t)
		two := s.track("1. Two")
		_, err := s.db.ExecContext(t.Context(), "UPDATE catalog_tracks SET duration=300, isrc='A' WHERE title='1. Two'; UPDATE tracks SET isrc='A' WHERE title='1. Two'")
		require.NoError(t, err)
		writeFLAC(t, s.path("Y/1. Two.flac"), map[string][]string{"ISRC": {"B"}, "TITLE": {"Else"}, "URL": {"https://example.com/else"}})
		s.sync()
		require.Nil(t, s.track("1. Two").FilePath)
		_, err = s.db.ExecContext(t.Context(), "UPDATE catalog_tracks SET duration=2 WHERE title='1. Two'")
		require.NoError(t, err)
		writeFLAC(t, s.path("back.flac"), map[string][]string{"GENRE": {"House"}, "ISRC": {"A"}, "TITLE": {"1. Two"}})
		s.sync()
		back := s.track("1. Two")
		require.Equal(t, []string{two.Uuid, "House", "back.flac"}, []string{back.Uuid, *back.Genre, *back.FilePath})
	})

	t.Run("stale playlist edited", func(t *testing.T) {
		s := newSynced(t)
		old := s.load()
		playlist := old.CatalogPlaylists[slices.IndexFunc(old.CatalogPlaylists, func(p cdb.CatalogPlaylist) bool { return p.Name == "Set" })].Uuid
		entries := func() []string {
			var out []string
			for _, e := range s.load().CatalogPlaylistTracks {
				if e.PlaylistUuid == playlist {
					out = append(out, e.CatalogTrackUuid)
				}
			}
			return out
		}
		before := entries()
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("Two.flac")))
		s.sync()
		writeFLAC(t, s.path("Y/3. New.flac"), map[string][]string{"TITLE": {"New"}})
		f, err := os.OpenFile(s.path("Y/Set.m3u8"), os.O_APPEND|os.O_WRONLY, 0)
		require.NoError(t, err)
		_, err = f.WriteString("\n3. New.flac\n")
		require.NoError(t, errors.Join(err, f.Close()))
		s.sync()
		after := entries()
		require.Len(t, after, len(before)+1)
		require.Equal(t, before, after[:len(before)])
	})

	t.Run("equal untagged files", func(t *testing.T) {
		s := newSynced(t)
		at := time.Now().Add(-time.Hour)
		for _, name := range []string{"a.flac", "b.flac"} {
			writeFLAC(t, s.path(name), map[string][]string{"ARTIST": {"A"}})
			require.NoError(t, os.Chtimes(s.path(name), at, at))
		}
		s.sync()
		require.NoError(t, os.Remove(s.path("a.flac")))
		writeFLAC(t, s.path("c.flac"), map[string][]string{"ARTIST": {"A"}})
		require.NoError(t, os.Chtimes(s.path("c.flac"), at, at))
		c := s.sync()
		require.Equal(t, []int{1, 1, 0}, []int{c.Added, c.Missing, c.Moved})
	})

	t.Run("closed subfolder", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.Chmod(s.path("X"), 0))
		t.Cleanup(func() { os.Chmod(s.path("X"), 0o755) })
		if _, err := os.ReadDir(s.path("X")); err == nil {
			t.Skip("permissions aren't enforced")
		}
		c := s.sync()
		require.NotEmpty(t, c.Skipped)
		require.False(t, c.Any())
	})

	t.Run("removed next to a broken entry", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.WriteFile(s.path("X/Mix.m3u"), []byte("1. One.flac\ngone.flac\n../Y/1. Two.flac\n"), 0o644))
		s.sync()
		require.Len(t, s.load().CatalogPlaylistTracks, 6)
		time.Sleep(2 * time.Millisecond)
		require.NoError(t, os.WriteFile(s.path("X/Mix.m3u"), []byte("1. One.flac\ngone.flac\n"), 0o644))
		s.sync()
		require.Len(t, s.load().CatalogPlaylistTracks, 5)
		require.False(t, s.sync().Any())
	})

	t.Run("playlist completed file by file", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.WriteFile(s.path("X/Mix.m3u"), []byte("a.flac\n1. One.flac\nb.flac\n../Y/1. Two.flac\nc.flac\n"), 0o644))
		s.sync()
		titles := func() []string {
			lib := s.load()
			var out []string
			for _, p := range lib.CatalogPlaylists {
				for _, e := range lib.CatalogPlaylistTracks {
					for _, ct := range lib.CatalogTracks {
						if p.Name == "Mix" && e.PlaylistUuid == p.Uuid && ct.Uuid == e.CatalogTrackUuid {
							out = append(out, *ct.Title)
						}
					}
				}
			}
			return out
		}
		require.Equal(t, []string{"One", "1. Two"}, titles())
		for _, step := range []struct {
			name string
			want []string
		}{
			{"b.flac", []string{"One", "b", "1. Two"}},
			{"c.flac", []string{"One", "b", "1. Two", "c"}},
			{"a.flac", []string{"a", "One", "b", "1. Two", "c"}},
		} {
			writeFLAC(t, s.path("X/"+step.name), map[string][]string{"TITLE": {strings.TrimSuffix(step.name, ".flac")}})
			s.sync()
			require.Equal(t, step.want, titles())
		}
	})

	t.Run("repeated entry moved", func(t *testing.T) {
		s := newSynced(t)
		before := s.load().CatalogPlaylistTracks
		require.NoError(t, os.Rename(s.path("Y/2. One.flac"), s.path("One.flac")))
		s.sync()
		time.Sleep(2 * time.Millisecond)
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("#EXTM3U\n2. One.flac\n1. Two.flac\n2. One.flac\n"), 0o644))
		s.sync()
		require.Equal(t, before, s.load().CatalogPlaylistTracks)
	})

	t.Run("playlist renamed then rewritten", func(t *testing.T) {
		s := newSynced(t)
		tracks := func() map[string]int {
			out, lib := map[string]int{}, s.load()
			for _, p := range lib.CatalogPlaylists {
				out[p.Name] = 0
				for _, e := range lib.CatalogPlaylistTracks {
					if e.PlaylistUuid == p.Uuid {
						out[p.Name]++
					}
				}
			}
			require.Len(t, out, len(lib.CatalogPlaylists))
			return out
		}
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("2. One.flac\ngone.flac\n1. Two.flac\n"), 0o644))
		s.sync()
		require.NoError(t, os.Rename(s.path("Y/Set.m3u8"), s.path("Y/Night.m3u8")))
		s.sync()
		require.Equal(t, map[string]int{"Night": 2, "X": 1}, tracks())
		writeFLAC(t, s.path("Y/New.flac"), map[string][]string{"TITLE": {"New"}})
		require.NoError(t, os.WriteFile(s.path("Y/Night.m3u8"), []byte("New.flac\n"), 0o644))
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("1. Two.flac\n2. One.flac\n1. Two.flac\n"), 0o644))
		s.sync()
		require.Equal(t, map[string]int{"Night": 1, "Set": 3, "X": 1}, tracks())
		require.False(t, s.sync().Any())
	})

	t.Run("one entry moved and another replaced", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.WriteFile(s.path("X/Mix.m3u"), []byte("1. One.flac\n../Y/1. Two.flac\n"), 0o644))
		s.sync()
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("Two.flac")))
		s.sync()
		writeFLAC(t, s.path("X/1. One.flac"), map[string][]string{"ISRC": {"NEW"}, "TITLE": {"New"}, "URL": {"https://example.com/new"}})
		s.sync()
		lib := s.load()
		mix := lib.CatalogPlaylists[slices.IndexFunc(lib.CatalogPlaylists, func(p cdb.CatalogPlaylist) bool { return p.Name == "Mix" })].Uuid
		var titles []string
		for _, e := range lib.CatalogPlaylistTracks {
			if e.PlaylistUuid == mix {
				titles = append(titles, *lib.CatalogTracks[slices.IndexFunc(lib.CatalogTracks, func(ct cdb.CatalogTrack) bool { return ct.Uuid == e.CatalogTrackUuid })].Title)
			}
		}
		require.Equal(t, []string{"New", "Two"}, titles)
	})

	t.Run("kept playlist and an unrelated one", func(t *testing.T) {
		s := newSynced(t)
		before := s.load()
		require.NoError(t, os.Remove(s.path("Y/Set.m3u8")))
		writeFLAC(t, s.path("Z/New.flac"), map[string][]string{"TITLE": {"New"}})
		require.NoError(t, os.WriteFile(s.path("Z/Set.m3u"), []byte("New.flac\n"), 0o644))
		other := s.path("Z/Other.m3u")
		require.NoError(t, os.WriteFile(other, []byte("../Y/2. One.flac\ngone.flac\n"), 0o644))
		require.NoError(t, os.Chtimes(other, time.Time{}, time.Now().Add(-time.Hour)))
		s.sync()
		after := s.load()
		require.Len(t, after.CatalogPlaylists, 4)
		require.Subset(t, after.CatalogPlaylists, before.CatalogPlaylists)
		require.Subset(t, after.CatalogPlaylistTracks, before.CatalogPlaylistTracks)
		require.Len(t, after.CatalogPlaylistTracks, len(before.CatalogPlaylistTracks)+2)
	})

	t.Run("playlists without files", func(t *testing.T) {
		s := newSynced(t)
		for _, dir := range []string{"X", "Y"} {
			require.NoError(t, os.WriteFile(s.path(dir+"/playlist.m3u"), []byte("gone.flac\n"), 0o644))
		}
		require.Equal(t, 2, s.sync().Playlists)
		require.False(t, s.sync().Any())
		require.Len(t, s.load().CatalogPlaylists, 4)
	})

	t.Run("album added", func(t *testing.T) {
		s := newSynced(t)
		tags := map[string][]string{"ALBUMARTIST": {"Various"}, "TITLE": {"New"}}
		writeFLAC(t, s.path("new.flac"), tags)
		s.sync()
		require.Nil(t, s.track("New").AlbumUuid)
		time.Sleep(2 * time.Millisecond)
		tags["ALBUM"] = []string{"Album"}
		writeFLAC(t, s.path("new.flac"), tags)
		s.sync()
		require.Equal(t, s.track("One").AlbumUuid, s.track("New").AlbumUuid)
	})

	t.Run("renamed file in an unedited playlist", func(t *testing.T) {
		s := newSynced(t)
		before := s.load().CatalogPlaylistTracks
		require.NoError(t, os.Rename(s.path("X/1. One.flac"), s.path("X/Uno.flac")))
		for range 3 {
			s.sync()
			require.Equal(t, before, s.load().CatalogPlaylistTracks)
		}
	})

	t.Run("unsearchable subfolder", func(t *testing.T) {
		s := newSynced(t)
		require.NoError(t, os.Chmod(s.path("X"), 0o444))
		t.Cleanup(func() { os.Chmod(s.path("X"), 0o755) })
		if _, err := os.Stat(s.path("X/1. One.flac")); err == nil {
			t.Skip("permissions aren't enforced")
		}
		c := s.sync()
		require.NotEmpty(t, c.Skipped)
		require.False(t, c.Any())
	})

	t.Run("moved root before a fingerprint", func(t *testing.T) {
		s := newSynced(t)
		setMD5(t, s.path("Y/1. Two.flac"), 1)
		to := filepath.Join(t.TempDir(), "Moved")
		require.NoError(t, os.Rename(s.root, to))
		s.root = to
		require.Equal(t, 3, s.sync().Moved)
		require.True(t, slices.ContainsFunc(s.load().CatalogTracks, func(c cdb.CatalogTrack) bool { return c.AudioFingerprint != nil }))
	})

	t.Run("only the cover changed", func(t *testing.T) {
		s := newSynced(t)
		file := s.path("Y/1. Two.flac")
		setMD5(t, file, 1)
		require.False(t, s.sync().Any())
		row := func() cdb.CatalogTrack {
			lib := s.load()
			return lib.CatalogTracks[slices.IndexFunc(lib.CatalogTracks, func(c cdb.CatalogTrack) bool { return *c.FilePath == "Y/1. Two.flac" })]
		}
		before := row()
		require.Equal(t, "flac-md5:"+strings.Repeat("01", 16), *before.AudioFingerprint)
		time.Sleep(2 * time.Millisecond)
		setCover(t, file, 1280)
		require.Equal(t, 1, s.sync().Changed)
		require.Equal(t, before.ObservedAt, row().ObservedAt)
		require.NotEqual(t, before.FileSize, row().FileSize)
		art := s.load().ArtworkFiles
		cfg, format, err := image.DecodeConfig(bytes.NewReader(art[len(art)-1].Data))
		require.NoError(t, err)
		require.Equal(t, []any{"jpeg", 240, 240, "image/jpeg"}, []any{format, cfg.Width, cfg.Height, *art[len(art)-1].Mime})
		setCover(t, file, 640)
		setMD5(t, file, 2)
		require.Equal(t, 1, s.sync().Changed)
		require.True(t, row().ObservedAt.After(before.ObservedAt.Time))
	})

	t.Run("artwork keeps newer columns", func(t *testing.T) {
		s := newSynced(t)
		file := s.path("Y/1. Two.flac")
		_, err := s.db.ExecContext(t.Context(), "ALTER TABLE artwork_files ADD COLUMN note TEXT; UPDATE artwork_files SET note = sha256")
		require.NoError(t, err)
		setCover(t, file, 640)
		require.NoError(t, os.Chtimes(file, time.Time{}, time.Now().Add(time.Second)))
		require.Equal(t, 1, s.sync().Changed)
		var changed, unnoted int
		require.NoError(t, s.db.QueryRowContext(t.Context(), "SELECT count(*) FILTER (WHERE note <> sha256), count(*) FILTER (WHERE note IS NULL) FROM artwork_files").Scan(&changed, &unnoted))
		require.Equal(t, []int{1, 0}, []int{changed, unnoted})
	})

	t.Run("artwork removed", func(t *testing.T) {
		s := newSynced(t)
		before := len(s.load().ArtworkFiles)
		f, err := mtag.Open(s.path("Y/1. Two.flac"))
		require.NoError(t, err)
		f.RemoveImages()
		require.NoError(t, errors.Join(f.Save(), f.Close(), os.Chtimes(s.path("Y/1. Two.flac"), time.Time{}, time.Now().Add(time.Second))))
		require.Equal(t, 1, s.sync().Changed)
		require.Len(t, s.load().ArtworkFiles, before-1)
	})

	t.Run("one file", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		c, err := folder.Sync(t.Context(), db, filepath.Join(fixture(t), "X", "1. One.flac"))
		require.NoError(t, err)
		require.Equal(t, 1, c.Added)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Equal(t, "1. One.flac", *lib.Tracks[0].FilePath)
		require.Equal(t, folder.FileCatalogKind, lib.Catalogs[1].Kind)
	})

	t.Run("one file renamed", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		root := t.TempDir()
		a, b := filepath.Join(root, "a.flac"), filepath.Join(root, "b.flac")
		writeFLAC(t, a, map[string][]string{"TITLE": {"One"}})
		_, err = folder.Sync(t.Context(), db, a)
		require.NoError(t, err)
		require.NoError(t, os.Rename(a, b))
		c, err := folder.Sync(t.Context(), db, b)
		require.NoError(t, err)
		require.Equal(t, []int{0, 1}, []int{c.Added, c.Moved})
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, lib.Tracks, 1)
		require.Len(t, lib.CatalogTracks, 1)
		require.Equal(t, "b.flac", *lib.Tracks[0].FilePath)
	})
}

func TestWritePlaylist(t *testing.T) {
	edit := func(t *testing.T, text string) (synced, string) {
		s := newSynced(t)
		writeFLAC(t, s.path("Y/3. Three.flac"), map[string][]string{"TITLE": {"Three"}})
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte(text), 0o600))
		require.NoError(t, os.Chmod(s.path("Y/Set.m3u8"), 0o600))
		s.sync()
		for _, p := range s.load().CatalogPlaylists {
			if p.Name == "Set" {
				return s, p.Uuid
			}
		}
		t.Fatal("no playlist")
		return s, ""
	}
	read := func(s synced) string {
		b, err := os.ReadFile(s.path("Y/Set.m3u8"))
		require.NoError(t, err)
		return string(b)
	}

	t.Run("reordered in the library", func(t *testing.T) {
		s, uuid := edit(t, "\ufeff#EXTM3U\r\n#EXTINF:2,One\r\n2. One.flac\r\ngone.flac\r\n1. Two.flac\r\n3. Three.flac\r\n")
		require.NoError(t, cdb.MovePlaylistTrack(t.Context(), s.db, uuid, 3, 1))
		moved := s.load().CatalogPlaylistTracks
		require.False(t, s.sync().Any())
		require.Equal(t, moved, s.load().CatalogPlaylistTracks)
		require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
		require.Equal(t, "\ufeff#EXTM3U\r\n3. Three.flac\r\n#EXTINF:2,One\r\n2. One.flac\r\ngone.flac\r\n1. Two.flac\r\n", read(s))
		require.False(t, s.sync().Any())
		require.Equal(t, moved, s.load().CatalogPlaylistTracks)
		st, err := os.Stat(s.path("Y/Set.m3u8"))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	})

	t.Run("reordered then a file arrives", func(t *testing.T) {
		s, uuid := edit(t, "1. Two.flac\n2. One.flac\nlate.flac\n")
		_, err := s.db.ExecContext(t.Context(), "ALTER TABLE catalog_playlist_tracks ADD COLUMN note INTEGER; UPDATE catalog_playlist_tracks SET note = position WHERE playlist_uuid=?", uuid)
		require.NoError(t, err)
		require.NoError(t, cdb.MovePlaylistTrack(t.Context(), s.db, uuid, 1, 2))
		writeFLAC(t, s.path("Y/late.flac"), map[string][]string{"TITLE": {"Late"}})
		s.sync()
		var notes string
		require.NoError(t, s.db.QueryRowContext(t.Context(), "SELECT json_group_array(note ORDER BY position) FROM catalog_playlist_tracks WHERE playlist_uuid=?", uuid).Scan(&notes))
		require.Equal(t, "[2,1,null]", notes)
		require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
		require.Equal(t, "2. One.flac\n1. Two.flac\nlate.flac\n", read(s))
	})

	t.Run("removed and moved tracks", func(t *testing.T) {
		s, uuid := edit(t, "#EXTINF:2,Two\n1. Two.flac\n2. One.flac\n3. Three.flac\n")
		_, err := s.db.ExecContext(t.Context(), "DELETE FROM catalog_playlist_tracks WHERE playlist_uuid=? AND position=2", uuid)
		require.NoError(t, err)
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("X/Two.flac")))
		s.sync()
		require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
		require.Equal(t, "#EXTINF:2,Two\n../X/Two.flac\n3. Three.flac\n", read(s))
		require.False(t, s.sync().Any())
	})

	t.Run("kept lines", func(t *testing.T) {
		for _, tc := range []struct {
			from, to         int64
			name, text, want string
		}{
			{from: 1, name: "same", text: "1. Two.flac\n2. One.flac\n1. Two.flac\ngone.flac\n", to: 1, want: "1. Two.flac\n2. One.flac\n1. Two.flac\ngone.flac\n"},
			{from: 2, name: "missing namesake", text: "1. Two.flac\nB/1. Two.flac\n2. One.flac\n", to: 1, want: "2. One.flac\n1. Two.flac\nB/1. Two.flac\n"},
			{from: 2, name: "track comments", text: "#EXTM3U\n# mine\n#EXTINF:2,Two\n#EXTVLCOPT:x\n1. Two.flac\n\n2. One.flac\n", to: 1, want: "#EXTM3U\n# mine\n\n2. One.flac\n#EXTINF:2,Two\n#EXTVLCOPT:x\n1. Two.flac\n"},
			{from: 1, name: "spaces", text: "#EXTINF:2,Two\n 1. Two.flac \n2. One.flac\t\n", to: 2, want: "2. One.flac\t\n#EXTINF:2,Two\n 1. Two.flac \n"},
			{from: 1, name: "no last newline", text: "1. Two.flac\n2. One.flac", to: 2, want: "2. One.flac\n1. Two.flac"},
			{from: 1, name: "unknown first", text: "#EXTINF:1,Gone\ngone.flac\n1. Two.flac\n2. One.flac\n", to: 2, want: "#EXTINF:1,Gone\ngone.flac\n2. One.flac\n1. Two.flac\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s, uuid := edit(t, tc.text)
				require.NoError(t, cdb.MovePlaylistTrack(t.Context(), s.db, uuid, tc.from, tc.to))
				require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
				require.Equal(t, tc.want, read(s))
				require.False(t, s.sync().Any())
			})
		}
	})

	t.Run("removed then renamed", func(t *testing.T) {
		s, uuid := edit(t, "1. Two.flac\n2. One.flac\n3. Three.flac\n")
		_, err := s.db.ExecContext(t.Context(), "DELETE FROM catalog_playlist_tracks WHERE playlist_uuid=? AND position=1", uuid)
		require.NoError(t, err)
		require.NoError(t, os.Rename(s.path("Y/1. Two.flac"), s.path("Y/Renamed.flac")))
		require.Zero(t, s.sync().Playlists)
		entries, err := cdb.New(s.db).ListPlaylistTracks(t.Context(), uuid)
		require.NoError(t, err)
		require.Len(t, entries, 2)
	})

	t.Run("name like a comment", func(t *testing.T) {
		s, uuid := edit(t, "1. Two.flac\nold/#1 hit.flac\n")
		writeFLAC(t, s.path("Y/old/#1 hit.flac"), map[string][]string{"TITLE": {"Hit"}})
		s.sync()
		require.NoError(t, os.Rename(s.path("Y/old/#1 hit.flac"), s.path("Y/#1 hit.flac")))
		s.sync()
		for range 2 {
			require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
			require.Equal(t, "1. Two.flac\n./#1 hit.flac\n", read(s))
			require.False(t, s.sync().Any())
			require.NoError(t, cdb.MovePlaylistTrack(t.Context(), s.db, uuid, 1, 1))
		}
	})

	t.Run("version 1 library", func(t *testing.T) {
		db, err := v1.Open(t.Context(), v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		require.ErrorContains(t, folder.WritePlaylist(t.Context(), db, v1test.Playlist), "cdb version 1 is read-only")
	})

	t.Run("read-only library", func(t *testing.T) {
		s := synced{root: fixture(t), t: t}
		path := filepath.Join(t.TempDir(), "main.cdb")
		db, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		defer db.Close()
		s.db = db
		s.sync()
		uuid := s.load().CatalogPlaylists[1].Uuid
		require.NoError(t, cdb.MovePlaylistTrack(t.Context(), db, uuid, 1, 2))
		before := read(s)
		quick, err := cdb.OpenQuick(t.Context(), path)
		require.NoError(t, err)
		defer quick.Close()
		require.Error(t, folder.WritePlaylist(t.Context(), quick, uuid))
		require.Equal(t, before, read(s))
	})

	t.Run("file moved to its line", func(t *testing.T) {
		s, uuid := edit(t, "1. Two.flac\nThree.flac\n2. One.flac\n")
		require.NoError(t, os.Rename(s.path("Y/3. Three.flac"), s.path("Y/Three.flac")))
		s.sync()
		require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
		require.Equal(t, "1. Two.flac\nThree.flac\n2. One.flac\n", read(s))
		entries, err := cdb.New(s.db).ListPlaylistTracks(t.Context(), uuid)
		require.NoError(t, err)
		require.Len(t, entries, 3)
	})

	t.Run("edited file", func(t *testing.T) {
		s, uuid := edit(t, "1. Two.flac\n2. One.flac\n")
		require.NoError(t, cdb.MovePlaylistTrack(t.Context(), s.db, uuid, 1, 2))
		time.Sleep(2 * time.Millisecond)
		require.NoError(t, os.WriteFile(s.path("Y/Set.m3u8"), []byte("3. Three.flac\n1. Two.flac\n"), 0o600))
		require.ErrorIs(t, folder.WritePlaylist(t.Context(), s.db, uuid), folder.ErrPlaylistChanged)
		s.sync()
		require.NoError(t, folder.WritePlaylist(t.Context(), s.db, uuid))
		require.Equal(t, "3. Three.flac\n1. Two.flac\n", read(s))
	})

	t.Run("made in the library", func(t *testing.T) {
		s := newSynced(t)
		uuid := cdb.NewUUID()
		require.NoError(t, cdb.New(s.db).InsertCatalogPlaylist(t.Context(), cdb.InsertCatalogPlaylistParams{CatalogUuid: s.load().CatalogPlaylists[0].CatalogUuid, Kind: "playlist", Name: "Mine", Uuid: uuid}))
		require.ErrorContains(t, folder.WritePlaylist(t.Context(), s.db, uuid), "didn't come from a file")
		require.False(t, s.sync().Any())
	})
}
