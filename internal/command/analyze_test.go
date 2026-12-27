package command

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

const envFake = "CDB_TEST_FAKE_DEADBEA7"

func TestMain(m *testing.M) {
	switch os.Getenv(envFake) {
	case "1":
		os.Exit(fakeAnalyzer(os.Args[1:]))
	case "long":
		fmt.Println(os.Args[3])
		fmt.Println("  go 1/1 track 1")
		fmt.Println(strings.Repeat("a", 200<<10))
		fmt.Println(strings.Repeat("b", 2<<20))
		fmt.Println("  go: 1 analyzed, 0 failed, 0 up to date")
		os.Exit(0)
	case "killed":
		p, _ := os.FindProcess(os.Getpid())
		_ = p.Kill()
		select {}
	}
	os.Exit(m.Run())
}

// ! fakeAnalyzer stands in for deadbea7: it prints the lines deadbea7 analyze prints, and the number of
// ! tracks it finds in the library, which the import must have saved before it starts.
func fakeAnalyzer(args []string) int {
	if len(args) != 3 || args[0] != "analyze" || args[1] != "-fill" {
		fmt.Fprintf(os.Stderr, "deadbea7: unexpected arguments %q\n", args)
		return 2
	}
	db, err := cdb.OpenReadOnly(context.Background(), args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "deadbea7:", err)
		return 1
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM tracks").Scan(&n); err != nil {
		fmt.Fprintln(os.Stderr, "deadbea7:", err)
		return 1
	}
	fmt.Println(args[2])
	for i := range n {
		fmt.Printf("  go %d/%d track %d\n", i+1, n, i+1)
	}
	fmt.Fprintln(os.Stderr, "deadbea7: track 1: broken")
	fmt.Printf("  go: %d analyzed, 1 failed, 0 up to date\n", n-1)
	return 1
}

func fakePath(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	name := analyzer
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	require.NoError(t, os.Symlink(exe, filepath.Join(dir, name)))
	t.Setenv("PATH", dir)
	t.Setenv(envFake, "1")
}

func TestImportAnalyze(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("..", "..", "itunes", "testdata", "library.xml"))
	require.NoError(t, err)
	folder := t.TempDir()
	lib := filepath.Join(folder, "main.cdb")
	for _, p := range []string{"iTunes Media/Music/The Band/Debut/01 Opening & Closing.mp3", "Unmanaged/02 Second Song.m4a"} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(folder, p), nil, 0o644))
	}

	t.Run("rejects", func(t *testing.T) {
		code, _, stderr := run(t, "import", "-analyze", fixture)
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "needs -o LIBRARY.cdb")
		code, _, stderr = run(t, "import", "-o", filepath.Join(t.TempDir(), "bad.cdb"), filepath.Join(t.TempDir(), "gone.xml"))
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "no such file")
	})

	t.Run("library with other tracks", func(t *testing.T) {
		music := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(music, "a.mp3"), []byte("not audio"), 0o644))
		other := filepath.Join(t.TempDir(), "main.cdb")
		code, _, stderr := run(t, "import", "-o", other, music)
		require.Zero(t, code, stderr)
		code, _, stderr = run(t, "import", "-analyze", "-o", other, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, other+" already has tracks from another source")
		db, err := cdb.OpenReadOnly(t.Context(), other)
		require.NoError(t, err)
		defer db.Close()
		var tracks int
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM tracks").Scan(&tracks))
		require.Equal(t, 1, tracks)
	})

	t.Run("without deadbea7", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		other := filepath.Join(t.TempDir(), "main.cdb")
		code, stdout, stderr := run(t, "import", "-analyze", "-o", other, fixture)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "3 tracks and 5 playlists imported")
		require.Equal(t, "cdb: to analyze the library, install deadbea7: "+analyzerInstall+"\n", stderr)
	})

	t.Run("analyzes after the import", func(t *testing.T) {
		fakePath(t)
		code, stdout, stderr := run(t, "import", "-analyze", "-o", lib, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "3 tracks and 5 playlists imported")
		require.Contains(t, stdout, "  analyzing: 1 of 3 tracks\n")
		require.Contains(t, stdout, "  analyzing: 3 of 3 tracks\n")
		require.Contains(t, stdout, "  go: 2 analyzed, 1 failed")
		require.NotContains(t, stdout, "track 2")
		require.Equal(t, 1, strings.Count(stdout, lib+"\n"))
		require.Equal(t, "deadbea7: track 1: broken\n", stderr)
	})

	t.Run("continues", func(t *testing.T) {
		fakePath(t)
		code, stdout, _ := run(t, "import", "-analyze", "-o", lib, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "already imported from")
		require.Contains(t, stdout, "  analyzing: 3 of 3 tracks\n")
		code, _, stderr := run(t, "import", "-o", lib, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "already imported")
	})

	t.Run("killed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("a killed process on Windows exits with status 1")
		}
		fakePath(t)
		t.Setenv(envFake, "killed")
		code, _, stderr := run(t, "import", "-analyze", "-o", lib, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "cdb: deadbea7: signal: killed")
	})

	t.Run("files elsewhere", func(t *testing.T) {
		fakePath(t)
		code, stdout, stderr := run(t, "import", "-analyze", "-o", filepath.Join(t.TempDir(), "main.cdb"), fixture)
		require.Zero(t, code)
		require.NotContains(t, stdout, "analyzing")
		require.Contains(t, stderr, "no track files under")
	})

	t.Run("long lines", func(t *testing.T) {
		fakePath(t)
		t.Setenv(envFake, "long")
		music := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(music, "a.mp3"), []byte("not audio"), 0o644))
		done := make(chan struct{})
		var code int
		var stdout, stderr string
		go func() {
			defer close(done)
			code, stdout, stderr = run(t, "import", "-analyze", music)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("cdb import -analyze hangs on a long line from deadbea7")
		}
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "\n"+strings.Repeat("a", 200<<10)+"\n")
		require.Contains(t, stderr, "token too long")
	})

	t.Run("folder", func(t *testing.T) {
		fakePath(t)
		music := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(music, "a.mp3"), []byte("not audio"), 0o644))
		code, stdout, _ := run(t, "import", "-analyze", music)
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "1 files added")
		require.Contains(t, stdout, "  analyzing: 1 of 1 tracks\n")
	})
}

func TestFilesUnder(t *testing.T) {
	root := t.TempDir()
	var lib cdb.Library
	for i := range 150 {
		path := fmt.Sprintf("Music/%03d.mp3", i)
		lib.Tracks = append(lib.Tracks, cdb.Track{FilePath: &path, Uuid: cdb.NewUUID()})
	}
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, cdb.Save(t.Context(), db, lib))

	t.Run("none there", func(t *testing.T) {
		found, err := filesUnder(t.Context(), db, root)
		require.NoError(t, err)
		require.False(t, found)
	})

	t.Run("only the last 30 there", func(t *testing.T) {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "Music"), 0o755))
		for _, track := range lib.Tracks[120:] {
			require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(*track.FilePath)), nil, 0o644))
		}
		found, err := filesUnder(t.Context(), db, root)
		require.NoError(t, err)
		require.True(t, found)
	})
}
