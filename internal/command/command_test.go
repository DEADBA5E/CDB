package command

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/DEADBA5E/CDB/internal/v2test"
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
		for _, tc := range []struct {
			args []string
			name string
		}{
			{args: []string{"import"}, name: "library"},
			{args: []string{"import", music, "-o"}, name: "named library"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v1 := v1test.File(t, "../..", "")
				before, err := os.ReadFile(v1)
				require.NoError(t, err)
				code, stdout, stderr := run(t, append(tc.args, v1)...)
				require.Equal(t, 1, code)
				require.Empty(t, stdout)
				require.Contains(t, stderr, "cdb schema 1 is read-only")
				require.NotContains(t, stderr, "use -o")
				after, err := os.ReadFile(v1)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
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

func TestMigrate(t *testing.T) {
	t.Run("backs up and migrates", func(t *testing.T) {
		lib := v2test.File(t, "../..", "")
		code, stdout, stderr := run(t, "migrate", "-backup", lib)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, lib+": migration ")
		db, err := cdb.OpenReadOnly(t.Context(), lib)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		db, err = cdb.OpenReadOnly(t.Context(), lib+".bak")
		require.NoError(t, err)
		require.NoError(t, db.Close())

		code, _, stderr = run(t, "migrate", "-backup", lib)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "back up")
		code, _, stderr = run(t, "migrate", lib)
		require.Equal(t, 0, code, stderr)
	})

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			code int
			name string
			want string
		}{
			{args: []string{"migrate"}, code: 2, name: "no file", want: "want FILE..."},
			{args: []string{"migrate", filepath.Join(t.TempDir(), "gone.cdb")}, code: 1, name: "missing", want: "gone.cdb"},
			{args: []string{"migrate", v1test.File(t, "../..", "")}, code: 1, name: "version 1", want: "read-only"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, _, stderr := run(t, tc.args...)
				require.Equal(t, tc.code, code, stderr)
				require.Contains(t, stderr, tc.want)
			})
		}
	})
}
