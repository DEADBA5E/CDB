package command

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	minor, err := v2.Minor()
	require.NoError(t, err)
	latest := fmt.Sprintf("2.%d", minor)

	t.Run("minor version", func(t *testing.T) {
		file := sample(t, "v2.0.cdb")
		code, _, stderr := run(t, "import", t.TempDir(), "-o", file)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "run cdb migrate")
		code, stdout, _ := run(t, "migrate", file)
		require.Zero(t, code)
		require.Equal(t, file+": version 2.0 to "+latest+"\n", stdout)
		_, stdout, _ = run(t, "migrate", file)
		require.Equal(t, file+": version "+latest+"\n", stdout)
		_, stdout, _ = run(t, "version", file)
		require.Equal(t, file+": "+latest+"\n", stdout)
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
		require.Equal(t, file+": version "+latest+"\n", stdout)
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
		require.Equal(t, out+": version 1.0 to "+latest+"\n", stdout)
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

func hashOf(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return sha256.Sum256(data)
}

func alter(t *testing.T, path, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(statement)
	require.NoError(t, err)
}

func TestDryRun(t *testing.T) {
	steps := map[int]string{
		1: "  2.1: +table schema_versions\n",
		2: "  2.2: +catalog_tracks.track_count INTEGER NULL, +catalog_tracks.disc_count INTEGER NULL, +tracks.track_count INTEGER NULL, +tracks.disc_count INTEGER NULL\n",
		3: "  2.3: +waveforms.data_packed BLOB NULL\n",
	}
	minor, err := v2.Minor()
	require.NoError(t, err)
	require.Len(t, steps, int(minor), "add the label of the new migration")

	t.Run("older minor versions", func(t *testing.T) {
		for from := range int(minor) {
			file := sample(t, fmt.Sprintf("v2.%d.cdb", from))
			before := hashOf(t, file)
			code, stdout, stderr := run(t, "migrate", "-n", file)
			require.Zero(t, code, stderr)
			want := fmt.Sprintf("%s: 2.%d, would migrate to 2.%d\n", file, from, minor)
			for to := from + 1; to <= int(minor); to++ {
				want += steps[to]
			}
			require.Equal(t, want+"nothing written\n", stdout)
			require.Equal(t, before, hashOf(t, file))
		}
	})

	t.Run("latest", func(t *testing.T) {
		file := sample(t, fmt.Sprintf("v2.%d.cdb", minor))
		code, stdout, _ := run(t, "migrate", "-n", file)
		require.Zero(t, code)
		require.Equal(t, fmt.Sprintf("%s: 2.%d, up to date\n", file, minor), stdout)
	})

	t.Run("version 1", func(t *testing.T) {
		file := sample(t, "v1.cdb")
		before := hashOf(t, file)
		code, stdout, _ := run(t, "migrate", "-n", file)
		require.Equal(t, 1, code)
		require.Equal(t, file+": 1.0, needs -o NEW.cdb to make a version 2 copy\n", stdout)
		require.Equal(t, before, hashOf(t, file))
	})

	t.Run("migration that fails", func(t *testing.T) {
		file := sample(t, "v2.0.cdb")
		alter(t, file, "CREATE TABLE schema_versions (applied_at DATETIME NOT NULL, minor INTEGER NOT NULL PRIMARY KEY)")
		before := hashOf(t, file)
		const failure = "2.1: FAILS: SQL logic error: table schema_versions already exists (1)"
		code, stdout, _ := run(t, "migrate", "-n", file)
		require.Equal(t, 1, code)
		require.Equal(t, fmt.Sprintf("%s: 2.0, would migrate to 2.%d\n  %s\nnothing written\n", file, minor, failure), stdout)
		require.Equal(t, before, hashOf(t, file))
		code, _, stderr := run(t, "migrate", file)
		require.Equal(t, 1, code)
		require.Equal(t, "cdb: "+file+": "+failure+"\n", stderr)
		require.Equal(t, before, hashOf(t, file))
	})

	t.Run("result that fails the checks", func(t *testing.T) {
		file := sample(t, "v2.0.cdb")
		alter(t, file, "UPDATE catalogs SET kind = 'folder' WHERE kind = 'main'")
		before := hashOf(t, file)
		const failure = "would not commit: cdb requires exactly one main catalog row"
		code, stdout, _ := run(t, "migrate", "-n", file)
		require.Equal(t, 1, code)
		want := fmt.Sprintf("%s: 2.0, would migrate to 2.%d\n", file, minor)
		for to := 1; to <= int(minor); to++ {
			want += steps[to]
		}
		require.Equal(t, want+"  "+failure+"\nnothing written\n", stdout)
		require.Equal(t, before, hashOf(t, file))
		code, _, stderr := run(t, "migrate", file)
		require.Equal(t, 1, code)
		require.Equal(t, "cdb: "+file+": "+failure+"\n", stderr)
		require.Equal(t, before, hashOf(t, file))
	})

	t.Run("change that needs a major version", func(t *testing.T) {
		var b strings.Builder
		ok := tool{}.writeSteps(&b, []stepView{{labels: []label{{text: "+notes.body TEXT NULL"}, {major: true, text: "new trigger notes_insert"}}, minor: 4}})
		require.False(t, ok)
		require.Equal(t, "  2.4: +notes.body TEXT NULL, new trigger notes_insert\n  2.4: needs a new major version, not a minor one\n", b.String())
		b.Reset()
		require.False(t, tool{color: true}.writeSteps(&b, []stepView{{labels: []label{{major: true, text: "new trigger notes_insert"}}, minor: 4}}))
		require.Equal(t, "  \x1b[36m2.4:\x1b[0m \x1b[31mnew trigger notes_insert\x1b[0m\n  \x1b[36m2.4:\x1b[0m \x1b[31mneeds a new major version, not a minor one\x1b[0m\n", b.String())
	})

	t.Run("colors", func(t *testing.T) {
		file := sample(t, fmt.Sprintf("v2.%d.cdb", minor-1))
		var out, errs bytes.Buffer
		code := newTool(&out, &errs, true).Run(t.Context(), []string{"migrate", "-n", file}, &out, &errs)
		require.Zero(t, code)
		tag, labels, _ := strings.Cut(strings.TrimSpace(steps[int(minor)]), " ")
		colored := strings.Split(labels, ", ")
		for i, label := range colored {
			colored[i] = "\x1b[32m" + label + "\x1b[0m"
		}
		require.Equal(t, fmt.Sprintf("\x1b[1m%s: 2.%d, would migrate to 2.%d\x1b[0m\n  \x1b[36m%s\x1b[0m %s\n\x1b[2mnothing written\x1b[0m\n", file, minor-1, minor, tag, strings.Join(colored, ", ")), out.String())
		out.Reset()
		code = newTool(&out, &errs, true).Run(t.Context(), []string{"migrate", file}, &out, &errs)
		require.Zero(t, code)
		require.Equal(t, fmt.Sprintf("%s: version 2.%d to 2.%d\n", file, minor-1, minor), out.String())
	})

	t.Run("no color off a terminal or with NO_COLOR", func(t *testing.T) {
		require.False(t, isTerminal(&bytes.Buffer{}))
		f, err := os.Open(os.DevNull)
		require.NoError(t, err)
		defer f.Close()
		require.False(t, isTerminal(f))
		t.Setenv("NO_COLOR", "")
		require.True(t, colorOn(true))
		t.Setenv("NO_COLOR", "1")
		require.False(t, colorOn(true))
	})

	t.Run("with -o", func(t *testing.T) {
		code, _, stderr := run(t, "migrate", "-n", "-o", filepath.Join(t.TempDir(), "new.cdb"), sample(t, "v1.cdb"))
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "-n and -o don't go together")
	})
}
