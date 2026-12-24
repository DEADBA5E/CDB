package main

import (
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	music := t.TempDir()
	song, text, lib := filepath.Join(music, "a.mp3"), filepath.Join(music, "a.txt"), filepath.Join(t.TempDir(), "main.cdb")
	require.NoError(t, os.WriteFile(song, []byte("not audio"), 0o644))
	require.NoError(t, os.WriteFile(text, nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(music, "Set.m3u"), []byte("a.mp3\n"), 0o644))

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			name string
			want string
		}{
			{args: []string{"import", music}, name: "arguments", want: "usage"},
			{args: []string{"export", music, lib}, name: "command", want: "usage"},
			{args: []string{"import", filepath.Join(music, "gone"), lib}, name: "missing", want: "no such file"},
			{args: []string{"import", text, lib}, name: "other file", want: "neither a folder nor an audio file"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.ErrorContains(t, run(t.Context(), tc.args), tc.want)
				require.NoFileExists(t, lib)
			})
		}
	})

	t.Run("folder", func(t *testing.T) {
		require.NoError(t, run(t.Context(), []string{"import", music, lib}))
		db, err := cdb.OpenReadOnly(t.Context(), lib)
		require.NoError(t, err)
		defer db.Close()
		got, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, got.CatalogPlaylists, 1)
	})
}
