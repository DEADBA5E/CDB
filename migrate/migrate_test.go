package migrate_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/DEADBA5E/CDB/migrate"
	v1 "github.com/DEADBA5E/CDB/v1"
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

		db, err := v1.Open(t.Context(), src)
		require.NoError(t, err)
		defer db.Close()
		want, err := v2.Load(t.Context(), db)
		require.NoError(t, err)

		require.Equal(t, got.Artists[0].Uuid, *got.Tracks[0].ArtistUuid)
		require.Equal(t, got.Artists[1].Uuid, *got.Tracks[0].ComposerUuid)
		require.Equal(t, got.Albums[0].Uuid, *got.Tracks[0].AlbumUuid)
		require.Equal(t, got.Artists[0].Uuid, *got.Albums[0].ArtistUuid)
		require.Len(t, got.Catalogs, len(want.Catalogs))
		for i := range want.Catalogs {
			if want.Catalogs[i].Kind == "main" {
				require.NotEqual(t, "main", got.Catalogs[i].Uuid)
				want.Catalogs[i].Uuid = got.Catalogs[i].Uuid
			}
		}
		for i := range want.Artists {
			want.Artists[i].Uuid = got.Artists[i].Uuid
		}
		for i := range want.Albums {
			want.Albums[i].Uuid, want.Albums[i].ArtistUuid = got.Albums[i].Uuid, got.Albums[i].ArtistUuid
		}
		for i := range want.CatalogFiles {
			want.CatalogFiles[i].Uuid = got.CatalogFiles[i].Uuid
		}
		for i := range want.Tracks {
			w, g := &want.Tracks[i], got.Tracks[i]
			w.AlbumUuid, w.ArtistUuid, w.ComposerUuid, w.OriginalArtistUuid, w.RemixerUuid = g.AlbumUuid, g.ArtistUuid, g.ComposerUuid, g.OriginalArtistUuid, g.RemixerUuid
		}
		require.NotEmpty(t, want.ActivityChanges)
		want.ActivityChanges = got.ActivityChanges
		require.Empty(t, got.ActivityChanges)
		require.ElementsMatch(t, want.AnalysisFiles, got.AnalysisFiles)
		want.AnalysisFiles = got.AnalysisFiles
		require.Equal(t, want, got)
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
