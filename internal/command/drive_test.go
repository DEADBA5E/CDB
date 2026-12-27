package command

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
	cdb "github.com/DEADBA5E/CDB/v2"
)

func TestImportDrive(t *testing.T) {
	drive := func(t *testing.T, without ...string) string {
		t.Helper()
		root := t.TempDir()
		require.NoError(t, os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "testdata", "wired"))))
		for _, name := range without {
			require.NoError(t, os.Remove(filepath.Join(root, filepath.FromSlash(name))))
		}
		return root
	}
	t.Run("databases", func(t *testing.T) {
		for _, tc := range []struct {
			kind    string
			name    string
			src     string
			without []string
		}{
			{kind: onelib.CatalogKind, name: "both"},
			{kind: pdb.CatalogKind, name: "only an export.pdb", without: []string{onelib.LibraryPath}},
			{kind: pdb.CatalogKind, name: "the export.pdb by name", src: pdb.Path},
			{kind: onelib.CatalogKind, name: "the OneLibrary by name", src: onelib.LibraryPath},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := drive(t, tc.without...)
				lib, src := filepath.Join(root, "main.cdb"), filepath.Join(root, filepath.FromSlash(tc.src))
				code, stdout, stderr := run(t, "import", "-o", lib, src)
				require.Zero(t, code, stderr)
				require.Contains(t, stdout, "1 tracks and 2 playlists imported from "+src)
				db, err := cdb.OpenReadOnly(t.Context(), lib)
				require.NoError(t, err)
				defer db.Close()
				var kind string
				require.NoError(t, db.QueryRowContext(t.Context(), "SELECT kind FROM catalogs WHERE kind != 'main'").Scan(&kind))
				require.Equal(t, tc.kind, kind)
				code, _, stderr = run(t, "import", "-o", lib, src)
				require.Equal(t, 1, code)
				require.Contains(t, stderr, "already imported")
			})
		}
	})
	t.Run("rejects", func(t *testing.T) {
		root := drive(t)
		code, _, stderr := run(t, "import", root)
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "a rekordbox drive needs -o LIBRARY.cdb")
		require.NoFileExists(t, filepath.Join(root, "main.cdb"))
		code, _, stderr = run(t, "import", "-map", "/a=/b", "-o", filepath.Join(root, "main.cdb"), root)
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "-map is only for a .nml collection")
	})
	t.Run("drive with a library of its music", func(t *testing.T) {
		root, music := drive(t), t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(music, "a.mp3"), []byte("not audio"), 0o644))
		named := []string{"import", "-o", filepath.Join(t.TempDir(), "usb.cdb"), music}
		for _, args := range [][]string{{"import", music}, named} {
			code, _, stderr := run(t, args...)
			require.Zero(t, code, stderr)
		}
		require.NoError(t, os.CopyFS(music, os.DirFS(root)))
		for _, args := range [][]string{{"import", music}, named} {
			code, stdout, stderr := run(t, args...)
			require.Zero(t, code, stderr)
			require.Contains(t, stdout, "1 unchanged")
		}
		moved := filepath.Join(t.TempDir(), "moved")
		require.NoError(t, os.Rename(music, moved))
		code, stdout, stderr := run(t, "import", "-o", named[2], moved)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "0 files added")
		second := drive(t)
		require.NoError(t, os.WriteFile(filepath.Join(second, "b.mp3"), []byte("other audio"), 0o644))
		for _, want := range []string{"1 files added", "1 unchanged"} {
			code, stdout, stderr = run(t, "import", "-o", named[2], second)
			require.Zero(t, code, stderr)
			require.Contains(t, stdout, want)
		}
	})
	t.Run("empty library on the drive", func(t *testing.T) {
		root := drive(t)
		lib := filepath.Join(root, "main.cdb")
		db, err := cdb.Open(t.Context(), lib)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		code, _, stderr := run(t, "import", root)
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "needs -o LIBRARY.cdb")
		code, stdout, stderr := run(t, "import", "-o", lib, root)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "1 tracks and 2 playlists imported")
	})
	t.Run("drive with several libraries", func(t *testing.T) {
		root := drive(t)
		for _, name := range []string{"a.cdb", "b.cdb"} {
			db, err := cdb.Open(t.Context(), filepath.Join(root, name))
			require.NoError(t, err)
			require.NoError(t, db.Close())
		}
		code, _, stderr := run(t, "import", root)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "has several libraries")
		code, _, stderr = run(t, "import", filepath.Join(root, filepath.FromSlash(pdb.Path)))
		require.Equal(t, 2, code)
		require.Contains(t, stderr, "needs -o LIBRARY.cdb")
	})
	t.Run("analyze", func(t *testing.T) {
		fakePath(t)
		code, stdout, stderr := run(t, "import", "-analyze", "-o", filepath.Join(t.TempDir(), "main.cdb"), drive(t))
		require.Zero(t, code)
		require.Contains(t, stdout, "skipped 1 My Tag of a track")
		require.Contains(t, stderr, "keep the library in the top folder of the drive")
	})
}
