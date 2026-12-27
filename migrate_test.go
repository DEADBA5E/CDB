package cdb_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/cockroachdb/errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/v2test"
	"github.com/stretchr/testify/require"
)

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func dumpAll(t *testing.T, db *sql.DB) map[string][]map[string]any {
	t.Helper()
	out := map[string][]map[string]any{}
	for _, table := range tables {
		out[table] = dump(t, db, table)
	}
	return out
}

func schemaText(t *testing.T, db *sql.DB) []string {
	t.Helper()
	var out []string
	for _, row := range query(t, db, "SELECT name, sql FROM main.sqlite_schema WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version' ORDER BY name") {
		out = append(out, row[0]+": "+row[1])
	}
	return out
}

func shapeJSON(t *testing.T, db *sql.DB) string {
	t.Helper()
	s, err := cdb.ReadShape(t.Context(), db)
	require.NoError(t, err)
	data, err := json.Marshal(s)
	require.NoError(t, err)
	return string(data)
}

func level(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	n, err := cdb.Level(t.Context(), db)
	require.NoError(t, err)
	return n
}

func head(t *testing.T) int64 {
	t.Helper()
	n, err := cdb.Head()
	require.NoError(t, err)
	return n
}

func TestMigrations(t *testing.T) {
	cdb.UseMigrations(t, map[string]string{fmt.Sprintf("%05d_test.sql", head(t)+1): "-- +goose Up\nALTER TABLE tracks ADD COLUMN test_count INTEGER; -- Test count.\nCREATE TABLE test_notes (uuid TEXT PRIMARY KEY);\n"})
	fresh, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	defer fresh.Close()

	t.Run("read only", func(t *testing.T) {
		for _, open := range []struct {
			name string
			open func(context.Context, string) (*sql.DB, error)
		}{
			{name: "read only", open: cdb.OpenReadOnly},
			{name: "quick", open: cdb.OpenQuick},
		} {
			t.Run(open.name, func(t *testing.T) {
				path := v2test.File(t, ".", "")
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				db, err := open.open(t.Context(), path)
				require.NoError(t, err)
				require.NoError(t, cdb.Validate(t.Context(), db))
				lib, err := cdb.Load(t.Context(), db)
				require.NoError(t, err)
				require.NotEmpty(t, lib.Tracks)
				var tracks, counted, notes int
				require.NoError(t, db.QueryRow("SELECT count(*), count(test_count), (SELECT count(*) FROM test_notes) FROM tracks").Scan(&tracks, &counted, &notes))
				require.Equal(t, []int{len(lib.Tracks), 0, 0}, []int{tracks, counted, notes})
				require.Equal(t, int64(2), level(t, db))
				require.NoError(t, db.Close())
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})

	t.Run("read while migrating", func(t *testing.T) {
		path := v2test.File(t, ".", "")
		reader, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		defer reader.Close()
		writer, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		require.Equal(t, head(t), level(t, writer))
		_, err = writer.Exec("UPDATE tracks SET test_count = 3")
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		_, err = cdb.Load(t.Context(), reader)
		require.NoError(t, err)
		again, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		defer again.Close()
		var counted int
		require.NoError(t, again.QueryRow("SELECT count(test_count) FROM tracks").Scan(&counted))
		require.Positive(t, counted)
	})

	t.Run("upgrades", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
			open   func(context.Context, string) (*sql.DB, error)
		}{
			{name: "open", open: cdb.Open},
			{name: "quick write", open: cdb.OpenQuickWrite},
			{change: "CREATE INDEX waveforms_kind ON waveforms(kind, analysis_uuid, waveform_id)", name: "with the waveform index", open: cdb.Open},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := v2test.File(t, ".", tc.change)
				before := dumpAll(t, openRaw(t, path))
				db, err := tc.open(t.Context(), path)
				require.NoError(t, err)
				defer db.Close()
				require.Equal(t, cdb.Version, userVersion(t, db))
				require.Equal(t, head(t), level(t, db))
				require.Equal(t, schemaText(t, fresh), schemaText(t, db))
				require.Equal(t, shapeJSON(t, fresh), shapeJSON(t, db))
				after := dumpAll(t, db)
				for table, rows := range before {
					require.Len(t, after[table], len(rows), table)
					for i, row := range rows {
						for column, value := range after[table][i] {
							old, kept := row[column]
							if kept {
								require.Equal(t, old, value, "%s.%s", table, column)
							} else {
								require.Nil(t, value, "%s.%s", table, column)
							}
						}
					}
				}
				require.NoError(t, cdb.Validate(t.Context(), db))
				ro, err := cdb.OpenReadOnly(t.Context(), path)
				require.NoError(t, err)
				require.NoError(t, ro.Close())
			})
		}
	})

	t.Run("upgrades once", func(t *testing.T) {
		rounds := 20
		if os.Getenv("CDB_STRESS") != "" {
			rounds = 500
		}
		openers := []func(context.Context, string) (*sql.DB, error){cdb.Open, cdb.OpenQuickWrite, cdb.OpenReadOnly, cdb.OpenQuick}
		for range rounds {
			path := v2test.File(t, ".", "")
			var wg sync.WaitGroup
			errs := make([]error, 8)
			for i := range errs {
				wg.Go(func() {
					db, err := openers[i%len(openers)](t.Context(), path)
					if err == nil {
						_, err = cdb.Load(t.Context(), db)
						err = errors.Join(err, db.Close())
					}
					errs[i] = err
				})
			}
			wg.Wait()
			for _, err := range errs {
				require.NoError(t, err)
			}
			var applied int
			require.NoError(t, openRaw(t, path).QueryRow("SELECT count(*) FROM goose_db_version").Scan(&applied))
			require.EqualValues(t, head(t), applied)
		}
	})

	t.Run("creates once", func(t *testing.T) {
		rounds := 10
		if os.Getenv("CDB_STRESS") != "" {
			rounds = 300
		}
		for range rounds {
			path := filepath.Join(t.TempDir(), "new.cdb")
			var wg sync.WaitGroup
			errs := make([]error, 8)
			for i := range errs {
				wg.Go(func() {
					db, err := cdb.Open(t.Context(), path)
					if err == nil {
						err = db.Close()
					}
					errs[i] = err
				})
			}
			wg.Wait()
			for _, err := range errs {
				require.NoError(t, err)
			}
			var applied, distinct int
			require.NoError(t, openRaw(t, path).QueryRow("SELECT count(*), count(DISTINCT version_id) FROM goose_db_version").Scan(&applied, &distinct))
			require.Equal(t, distinct, applied)
		}
	})

	t.Run("bad file stays", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
		}{
			{change: "PRAGMA foreign_keys=OFF; UPDATE analyses SET uuid='' WHERE uuid='00000000-0000-7000-8000-000000001002'", name: "empty key"},
			{change: "DELETE FROM catalogs WHERE kind='main'", name: "no main catalog"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := v2test.File(t, ".", tc.change)
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				for _, open := range []func(context.Context, string) (*sql.DB, error){cdb.Open, cdb.OpenQuickWrite} {
					db, err := open(t.Context(), path)
					if err == nil {
						require.NoError(t, cdb.Validate(t.Context(), db))
						require.NoError(t, db.Close())
						t.Fatal("opened")
					}
				}
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})

	t.Run("reader level", func(t *testing.T) {
		tests := []struct {
			name   string
			needs  int64
			refuse bool
		}{
			{name: "needs a newer reader", needs: 1, refuse: true},
			{name: "readable by this one", needs: 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, path := baseline(t)
				raw := openRaw(t, path)
				_, err := raw.Exec(fmt.Sprintf(`ALTER TABLE tracks ADD COLUMN later TEXT;
CREATE TABLE IF NOT EXISTS meta (id INTEGER PRIMARY KEY CHECK (id = 1), min_reader_level INTEGER NOT NULL DEFAULT 0);
INSERT OR REPLACE INTO meta (id, min_reader_level) VALUES (1, %d);
INSERT INTO goose_db_version (version_id, is_applied) VALUES (%d, 1)`, head(t)+tc.needs, head(t)+1))
				require.NoError(t, err)
				require.NoError(t, raw.Close())
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				for _, open := range []func(context.Context, string) (*sql.DB, error){cdb.Open, cdb.OpenQuickWrite, cdb.OpenReadOnly, cdb.OpenQuick} {
					db, err := open(t.Context(), path)
					if tc.refuse {
						require.ErrorIs(t, err, cdb.ErrTooNew)
						require.Nil(t, db)
						continue
					}
					require.NoError(t, err)
					require.NoError(t, db.Close())
				}
				if tc.refuse {
					after, err := os.ReadFile(path)
					require.NoError(t, err)
					require.Equal(t, before, after)
					return
				}
				db, err := cdb.Open(t.Context(), path)
				require.NoError(t, err)
				defer db.Close()
				_, err = db.Exec("UPDATE tracks SET title = 'Edited'")
				require.NoError(t, err)
			})
		}
	})

	t.Run("failure leaves the file", func(t *testing.T) {
		path := v2test.File(t, ".", "")
		before, err := os.ReadFile(path)
		require.NoError(t, err)
		db := openRaw(t, path)
		err = cdb.MigrateWith(t.Context(), db, "ALTER TABLE tracks ADD COLUMN later TEXT; SELECT * FROM no_such_table;")
		require.ErrorContains(t, err, "no_such_table")
		require.NoError(t, db.Close())
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})

	t.Run("newer file", func(t *testing.T) {
		tests := []struct {
			name string
			open func(context.Context, string) (*sql.DB, error)
		}{
			{name: "open", open: cdb.Open},
			{name: "quick", open: cdb.OpenQuick},
			{name: "quick write", open: cdb.OpenQuickWrite},
			{name: "read only", open: cdb.OpenReadOnly},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, path := baseline(t)
				raw := openRaw(t, path)
				require.NoError(t, cdb.MigrateWith(t.Context(), raw,
					"ALTER TABLE tracks ADD COLUMN later TEXT; UPDATE tracks SET later = 'kept'; CREATE TABLE later (uuid TEXT PRIMARY KEY);"))
				require.NoError(t, raw.Close())
				db, err := tc.open(t.Context(), path)
				require.NoError(t, err)
				defer db.Close()
				require.Equal(t, head(t)+1, level(t, db))
				lib, err := cdb.Load(t.Context(), db)
				require.NoError(t, err)
				require.NotEmpty(t, lib.Tracks)
				if tc.name == "quick" || tc.name == "read only" {
					return
				}
				track := lib.Tracks[0]
				track.Title = new("Edited")
				require.NoError(t, cdb.New(db).UpsertTrack(t.Context(), cdb.UpsertTrackParams(track)))
				require.NoError(t, cdb.Validate(t.Context(), db))
				var title, later string
				require.NoError(t, db.QueryRow("SELECT title, later FROM tracks WHERE uuid = ?", track.Uuid).Scan(&title, &later))
				require.Equal(t, []string{"Edited", "kept"}, []string{title, later})
			})
		}
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
		}{
			{change: "ALTER TABLE tracks DROP COLUMN title", name: "dropped column"},
			{change: "DROP INDEX catalog_tracks_track", name: "dropped index"},
			{change: "DELETE FROM goose_db_version WHERE version_id = 2", name: "no migration 2"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := v2test.File(t, ".", tc.change)
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				for _, open := range []func(context.Context, string) (*sql.DB, error){cdb.Open, cdb.OpenQuickWrite, cdb.OpenReadOnly} {
					db, err := open(t.Context(), path)
					require.Error(t, err)
					require.NotErrorIs(t, err, cdb.ErrNeedsMigration)
					require.Nil(t, db)
				}
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})

}

func TestMigrationFiles(t *testing.T) {
	entries, err := os.ReadDir("migrations")
	require.NoError(t, err)

	t.Run("last is the head", func(t *testing.T) {
		require.Equal(t, fmt.Sprintf("%05d", head(t)), strings.SplitN(entries[len(entries)-1].Name(), "_", 2)[0])
	})

	t.Run("only go up", func(t *testing.T) {
		for _, e := range entries[1:] {
			data, err := os.ReadFile("migrations/" + e.Name())
			require.NoError(t, err)
			require.NotContains(t, string(data), "+goose Down", e.Name())
			require.NotContains(t, strings.ToLower(string(data)), "user_version", e.Name())
		}
	})
}
