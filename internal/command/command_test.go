package command

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/stretchr/testify/require"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, err bytes.Buffer
	code = New(&out, &err).Run(t.Context(), args, &out, &err)
	return code, out.String(), err.String()
}

func TestImport(t *testing.T) {
	music := t.TempDir()
	song, text, lib := filepath.Join(music, "a.mp3"), filepath.Join(music, "a.txt"), filepath.Join(t.TempDir(), "music.cdb")
	require.NoError(t, os.WriteFile(song, []byte("not audio"), 0o644))
	require.NoError(t, os.WriteFile(text, nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(music, "Set.m3u"), []byte("a.mp3\ngone.mp3\n"), 0o644))

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			code int
			name string
			want string
		}{
			{args: []string{"import", music, lib}, code: 2, name: "arguments", want: "want [SRC]"},
			{args: []string{"import", "-o", music, lib}, code: 2, name: "swapped", want: "is not a .cdb"},
			{args: []string{"import", "-o", lib, filepath.Join(music, "gone")}, code: 1, name: "missing", want: "no such file"},
			{args: []string{"import", "-o", lib, text}, code: 1, name: "other file", want: "neither a folder nor an audio file"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, _, stderr := run(t, tc.args...)
				require.Equal(t, tc.code, code)
				require.Contains(t, stderr, tc.want)
				require.NoFileExists(t, lib)
			})
		}
	})

	t.Run("imports", func(t *testing.T) {
		for _, tc := range []struct {
			args    []string
			library string
			name    string
		}{
			{args: []string{"import", "-o", lib, music}, library: lib, name: "named library"},
			{args: []string{"import", lib}, library: lib, name: "library"},
			{args: []string{"import", music}, library: filepath.Join(music, "main.cdb"), name: "folder"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, stdout, stderr := run(t, tc.args...)
				require.Equal(t, 1, code)
				require.Contains(t, stderr, "cdb: skipped:")
				require.Contains(t, stdout, filepath.Base(tc.library)+"\n")
				db, err := cdb.OpenReadOnly(t.Context(), tc.library)
				require.NoError(t, err)
				defer db.Close()
				got, err := cdb.Load(t.Context(), db)
				require.NoError(t, err)
				require.Len(t, got.CatalogPlaylists, 1)
			})
		}
	})

	t.Run("version 1 library", func(t *testing.T) {
		v1 := filepath.Join(t.TempDir(), "v1.cdb")
		db, err := sql.Open("sqlite", v1)
		require.NoError(t, err)
		defer db.Close()
		schema, err := os.ReadFile("../../v1/schema.sql")
		require.NoError(t, err)
		_, err = db.Exec("CREATE TABLE goose_db_version (version_id INTEGER, is_applied INTEGER); INSERT INTO goose_db_version VALUES (1, 1);" + string(schema) + "; PRAGMA user_version=1")
		require.NoError(t, err)
		require.NoError(t, db.Close())
		before, err := os.ReadFile(v1)
		require.NoError(t, err)
		code, stdout, stderr := run(t, "import", "-o", v1, music)
		require.Equal(t, 1, code)
		require.Empty(t, stdout)
		require.Contains(t, stderr, "cdb schema 1 is read-only")
		require.NotContains(t, stderr, "skipped")
		after, err := os.ReadFile(v1)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})

	t.Run("nothing skipped", func(t *testing.T) {
		code, stdout, stderr := run(t, "import", t.TempDir())
		require.Zero(t, code)
		require.Empty(t, stderr)
		require.Contains(t, stdout, "0 files added")
	})

	t.Run("no music folder", func(t *testing.T) {
		device := filepath.Join(t.TempDir(), "device.cdb")
		db, err := cdb.Open(t.Context(), device)
		require.NoError(t, err)
		_, err = db.ExecContext(t.Context(), "INSERT INTO catalogs (kind, name, uuid) VALUES ('onelib', 'USB', ?)", cdb.NewUUID())
		require.NoError(t, err)
		require.NoError(t, db.Close())
		sidecar := filepath.Join(t.TempDir(), "gone.flac.cdb")
		db, err = cdb.Open(t.Context(), sidecar)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		for _, src := range []string{device, filepath.Dir(device), sidecar} {
			code, _, stderr := run(t, "import", src)
			require.Equal(t, 1, code)
			require.Contains(t, stderr, "has no music to import")
		}
	})
}
