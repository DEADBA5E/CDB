package v2test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// ! File makes a version 2 library at migration 2, as CDB wrote it before migrations, from the schema and
// ! fixture in the repository at root, then runs change on it.
func File(t *testing.T, root, change string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v2.cdb")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`BEGIN;
CREATE TABLE goose_db_version (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                version_id INTEGER NOT NULL,
                is_applied INTEGER NOT NULL,
                tstamp TIMESTAMP DEFAULT (datetime('now'))
        );
INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 1), (2, 1);
PRAGMA user_version=2`)
	require.NoError(t, err)
	for _, name := range []string{"testdata/baseline/schema.sql", "testdata/baseline/data.sql"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, name)
	}
	_, err = db.Exec("COMMIT;" + change)
	require.NoError(t, err)
	return path
}
