package cdbtest_test

import (
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/cdbtest"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
)

// ! TestShared turns the shared library into each of the databases that players read, and reads it back.
func TestShared(t *testing.T) {
	music := t.TempDir()
	db, err := cdbtest.Shared(t.Context(), music)
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, cdb.Validate(t.Context(), db))
	want := cdbtest.SharedTracks()
	for i := range want {
		want[i].File = "/" + want[i].File
	}
	t.Run("database", func(t *testing.T) {
		for _, tc := range []struct {
			database string
			name     string
			read     func(b []byte) (onelib.Tables, error)
		}{
			{database: onelib.LibraryPath, name: "OneLibrary", read: func(b []byte) (onelib.Tables, error) { return onelib.Read(t.Context(), b) }},
			{database: pdb.Path, name: "PDB", read: pdb.ReadAll},
		} {
			t.Run(tc.name, func(t *testing.T) {
				drive := t.TempDir()
				require.NoError(t, cdbtest.Drive(t.Context(), db, music, drive, tc.database))
				b, err := os.ReadFile(filepath.Join(drive, tc.database))
				require.NoError(t, err)
				tables, err := tc.read(b)
				require.NoError(t, err)
				tracks, playlists, err := cdbtest.FromTables(tables, func(p string) ([]byte, error) { return os.ReadFile(filepath.Join(drive, p)) })
				require.NoError(t, err)
				require.Equal(t, want, tracks)
				require.Equal(t, cdbtest.SharedPlaylists(), playlists)
			})
		}
	})
}
