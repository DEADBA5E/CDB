package migrate_test

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/DEADBA5E/CDB/migrate"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

func convert(t *testing.T, src string) v2.Library {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "new.cdb")
	require.NoError(t, migrate.V1ToV2(t.Context(), src, dst))
	db, err := v2.Open(t.Context(), dst)
	require.NoError(t, err)
	defer db.Close()
	lib, err := v2.Load(t.Context(), db)
	require.NoError(t, err)
	return lib
}

func TestV1ToV2(t *testing.T) {
	t.Run("keeps the library", func(t *testing.T) {
		src := v1test.File(t, "..", "")
		before, err := os.ReadFile(src)
		require.NoError(t, err)
		got := convert(t, src)
		after, err := os.ReadFile(src)
		require.NoError(t, err)
		require.Equal(t, before, after)

		track := got.Tracks[0]
		require.Equal(t, "Track", *track.Title)
		require.Equal(t, int64(12400), *track.Bpm100)
		require.Equal(t, got.Artists[0].Uuid, *track.ArtistUuid)
		require.Equal(t, got.Artists[1].Uuid, *track.ComposerUuid)
		require.Equal(t, got.Albums[0].Uuid, *track.AlbumUuid)
		require.Equal(t, got.Artists[0].Uuid, *got.Albums[0].ArtistUuid)
		require.Nil(t, got.Albums[1].ArtistUuid)
		require.Equal(t, "2026-10-15T23:03:52.000Z", track.AddedAt.Format(v2.TimeFormat))
		require.Equal(t, "2004-01-01T00:00:00.000Z", track.ReleasedAt.Format(v2.TimeFormat))
		require.Equal(t, "2026-10-15T00:00:00.000Z", got.Tracks[1].AddedAt.Format(v2.TimeFormat))
		require.Nil(t, got.Tracks[1].ReleasedAt)
		require.Nil(t, got.Tracks[1].ArtistUuid)

		require.Len(t, got.Catalogs, 2)
		require.Equal(t, "main", got.Catalogs[0].Kind)
		require.NotEqual(t, "main", got.Catalogs[0].Uuid)
		require.Equal(t, "deadca7://catalog", *got.Catalogs[1].SourceUri)
		require.Len(t, got.CatalogFiles, 1)
		require.Len(t, got.ArtworkFiles, 1)
		require.Len(t, got.Phrases, 1)
		require.Len(t, got.VBRInfos, 1)
		require.Len(t, got.CatalogTracks, 1)
		require.Equal(t, "/Music/Track.aiff", *got.CatalogTracks[0].FilePath)
		require.Len(t, got.CatalogPlaylists, 1)
		require.Len(t, got.CatalogPlaylistTracks, 1)

		beats, err := v2.DecodeBeats(got.BeatGrids[0].BeatsJson)
		require.NoError(t, err)
		require.Equal(t, []v2.Beat{{1, 12400, 2, 2000}, {2, 12400, 486, 486000}}, beats)
		var cues, files, waveforms []string
		for _, c := range got.Cues {
			cues = append(cues, *c.Kind)
		}
		for _, f := range got.AnalysisFiles {
			files = append(files, f.Kind)
		}
		for _, w := range got.Waveforms {
			waveforms = append(waveforms, *w.Kind)
		}
		require.Equal(t, []string{"hot_cue", "memory_cue", "hot_cue"}, cues)
		require.ElementsMatch(t, []string{"grid", "DAT", "EXT", "2EX", "three_band_scales"}, files)
		require.Equal(t, []string{"PWAV", "PWV2", "PWV3", "PWV4", "PWV5", "PWV6", "PWV7"}, waveforms)

		require.Len(t, got.Activities, 1)
		require.JSONEq(t, `{"action":"analyze","provider":"deadca7"}`, *got.Activities[0].OptionsJson)
		require.Equal(t, "[]", got.Activities[0].SrcJson)
		require.Empty(t, got.ActivityChanges)
	})

	t.Run("main catalog's rows", func(t *testing.T) {
		got := convert(t, v1test.File(t, "..", "INSERT INTO catalog_playlists (catalog_uuid, kind, name, uuid) VALUES ('main', 'playlist', 'Mine', '00000000-0000-7000-8000-00000000f009')"))
		require.Equal(t, got.Catalogs[0].Uuid, got.CatalogPlaylists[1].CatalogUuid)
	})

	t.Run("pending writes", func(t *testing.T) {
		src := v1test.File(t, "..", "")
		writer, err := sql.Open("sqlite", src)
		require.NoError(t, err)
		defer writer.Close()
		_, err = writer.Exec("PRAGMA journal_mode=WAL; UPDATE tracks SET title='Pending'")
		require.NoError(t, err)
		require.Equal(t, "Pending", *convert(t, src).Tracks[0].Title)
	})

	t.Run("new uuids each time", func(t *testing.T) {
		src := v1test.File(t, "..", "")
		one, two := convert(t, src), convert(t, src)
		require.NotEqual(t, one.Artists[0].Uuid, two.Artists[0].Uuid)
		require.NotEqual(t, one.Catalogs[0].Uuid, two.Catalogs[0].Uuid)
		require.Equal(t, one.Tracks[0].Uuid, two.Tracks[0].Uuid)
	})

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct{ change, name string }{
			{change: "UPDATE analyses SET uuid=NULL", name: "invalid file"},
			{change: "PRAGMA user_version=2", name: "version 2"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				require.Error(t, migrate.V1ToV2(t.Context(), v1test.File(t, "..", tc.change), filepath.Join(dir, "new.cdb")))
				left, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Empty(t, left)
			})
		}
	})

	t.Run("existing file", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "new.cdb")
		require.NoError(t, os.WriteFile(dst, []byte("mine"), 0o644))
		require.ErrorIs(t, migrate.V1ToV2(t.Context(), v1test.File(t, "..", ""), dst), fs.ErrExist)
		got, err := os.ReadFile(dst)
		require.NoError(t, err)
		require.Equal(t, "mine", string(got))
	})
}
