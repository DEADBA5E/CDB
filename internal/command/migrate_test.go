package command

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

func sample(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../testdata/samples", name))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o644))
	return path
}

func TestMigrate(t *testing.T) {
	t.Run("minor version", func(t *testing.T) {
		file := sample(t, "v2.0.cdb")
		code, _, stderr := run(t, "import", t.TempDir(), "-o", file)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "run cdb migrate")
		code, stdout, _ := run(t, "migrate", file)
		require.Zero(t, code)
		require.Equal(t, file+": version 2.0 to 2.1\n", stdout)
		_, stdout, _ = run(t, "migrate", file)
		require.Equal(t, file+": version 2.1\n", stdout)
		_, stdout, _ = run(t, "version", file)
		require.Equal(t, file+": 2.1\n", stdout)
	})

	t.Run("interrupted write", func(t *testing.T) {
		src, file := sample(t, "v2.0.cdb"), filepath.Join(t.TempDir(), "copy.cdb")
		writer, err := sql.Open("sqlite", src)
		require.NoError(t, err)
		defer writer.Close()
		writer.SetMaxOpenConns(1)
		_, err = writer.Exec("PRAGMA cache_size=1; BEGIN; UPDATE tracks SET title='Interrupted'; UPDATE waveforms SET data=zeroblob(100000)")
		require.NoError(t, err)
		for _, suffix := range []string{"", "-journal"} {
			data, err := os.ReadFile(src + suffix)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file+suffix, data, 0o644))
		}
		code, stdout, stderr := run(t, "migrate", file)
		require.Empty(t, stderr)
		require.Zero(t, code)
		require.Equal(t, file+": version 2.1\n", stdout)
		db, err := v2.OpenReadOnly(t.Context(), file)
		require.NoError(t, err)
		defer db.Close()
		tracks, err := v2.New(db).ListTracks(t.Context())
		require.NoError(t, err)
		require.Equal(t, "Track", *tracks[0].Title)
	})

	t.Run("major version", func(t *testing.T) {
		file, out := sample(t, "v1.cdb"), filepath.Join(t.TempDir(), "new.cdb")
		code, _, stderr := run(t, "migrate", file)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "cdb migrate -o")
		code, stdout, _ := run(t, "migrate", "-o", out, file)
		require.Zero(t, code)
		require.Equal(t, out+": version 1.0 to 2.1\n", stdout)
		code, _, _ = run(t, "migrate", "-o", out, file)
		require.Equal(t, 1, code)
	})

	t.Run("wrong use of -o", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "new.cdb")
		code, _, _ := run(t, "migrate", "-o", out, "a.cdb", "b.cdb")
		require.Equal(t, 2, code)
		code, _, stderr := run(t, "migrate", "-o", out, sample(t, "v2.0.cdb"))
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "upgraded in place")
		require.NoFileExists(t, out)
	})
}
