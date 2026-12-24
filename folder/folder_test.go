package folder_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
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
	_, err = folder.Import(t.Context(), db, root)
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
		_, err := folder.Import(t.Context(), db, root)
		require.ErrorIs(t, err, folder.ErrImported)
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
