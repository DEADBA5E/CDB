package command

import (
	"bytes"
	"database/sql"
	"net/url"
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

func levelOf(t *testing.T, path string) int64 {
	t.Helper()
	db, err := cdb.OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	defer db.Close()
	level, err := cdb.Level(t.Context(), db)
	require.NoError(t, err)
	return level
}

func TestMigrate(t *testing.T) {
	t.Run("import without music", func(t *testing.T) {
		lib := v2test.File(t, "../..", "")
		code, _, stderr := run(t, "import", lib)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "has no music to import")
	})

	t.Run("import migrates", func(t *testing.T) {
		lib := v2test.File(t, "../..", "")
		dir := filepath.Dir(lib)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.mp3"), []byte("not audio"), 0o644))
		raw, err := sql.Open("sqlite", lib)
		require.NoError(t, err)
		_, err = raw.Exec("INSERT INTO catalogs (uuid, kind, name, source_uri) VALUES ('00000000-0000-7000-8000-00000000d0f0', 'folder', 'Music', ?)", (&url.URL{Path: filepath.ToSlash(dir), Scheme: "file"}).String())
		require.NoError(t, err)
		require.NoError(t, raw.Close())
		require.Equal(t, int64(2), levelOf(t, lib))
		code, _, stderr := run(t, "import", dir)
		require.Equal(t, 0, code, stderr)
		require.Greater(t, levelOf(t, lib), int64(2))
	})

	t.Run("backs up and migrates", func(t *testing.T) {
		lib := v2test.File(t, "../..", "")
		code, stdout, stderr := run(t, "migrate", "-backup", lib)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, lib+": migration ")
		db, err := cdb.OpenReadOnly(t.Context(), lib)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		require.Equal(t, int64(2), levelOf(t, lib+".bak"))
		require.Greater(t, levelOf(t, lib), int64(2))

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

func TestPack(t *testing.T) {
	t.Run("packs and vacuums", func(t *testing.T) {
		lib := v2test.File(t, "../..", "UPDATE waveforms SET data = zeroblob(400)")
		code, stdout, stderr := run(t, "pack", "-vacuum", lib)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, lib+": packed 1 waveforms")
		db, err := cdb.OpenReadOnly(t.Context(), lib)
		require.NoError(t, err)
		defer db.Close()
		loaded, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Len(t, loaded.Waveforms, 1)
		require.Nil(t, loaded.Waveforms[0].Data)
		data, err := cdb.WaveformData(loaded.Waveforms[0])
		require.NoError(t, err)
		require.Equal(t, make([]byte, 400), data)

		code, stdout, stderr = run(t, "pack", lib)
		require.Equal(t, 0, code, stderr)
		require.Contains(t, stdout, "packed 0 waveforms")
	})

	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			code int
			name string
			want string
		}{
			{args: []string{"pack"}, code: 2, name: "no file", want: "want FILE..."},
			{args: []string{"pack", v1test.File(t, "../..", "")}, code: 1, name: "version 1", want: "read-only"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, _, stderr := run(t, tc.args...)
				require.Equal(t, tc.code, code, stderr)
				require.Contains(t, stderr, tc.want)
			})
		}
	})
}
