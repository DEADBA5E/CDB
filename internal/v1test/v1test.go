package v1test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

const Playlist = "00000000-0000-7000-8000-00000000f001"

// ! File makes a version 1 library from the schema and fixture in the repository at root, then runs change on it.
func File(t *testing.T, root, change string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v1.cdb")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec("BEGIN; CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY, version_id INTEGER NOT NULL, is_applied INTEGER NOT NULL); INSERT INTO goose_db_version(version_id, is_applied) VALUES (0, 1), (1, 1); PRAGMA user_version=1")
	require.NoError(t, err)
	for _, name := range []string{"v1/schema.sql", "testdata/v1/data.sql"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, name)
	}
	_, err = db.Exec("COMMIT;" + change)
	require.NoError(t, err)
	return path
}
