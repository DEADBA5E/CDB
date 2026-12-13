package cdb_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/stretchr/testify/require"
)

var tables = []string{
	cdb.TableAlbums, cdb.TableAnalyses, cdb.TableAnalysisFiles, cdb.TableArtists, cdb.TableArtworkFiles, cdb.TableBeats,
	cdb.TableCatalogFiles, cdb.TableCatalogPlaylistTracks, cdb.TableCatalogPlaylists, cdb.TableCatalogTracks, cdb.TableCatalogs,
	cdb.TableCues, cdb.TablePhrases, cdb.TableTracks, cdb.TableVBRInfo, cdb.TableWaveforms,
}

func baseline(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "baseline.cdb")
	db, err := cdb.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	data, err := os.ReadFile("testdata/baseline/data.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(data))
	require.NoError(t, err)
	return db, path
}

func dump(t *testing.T, db *sql.DB, table string) []map[string]any {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table + " ORDER BY rowid")
	require.NoError(t, err)
	defer rows.Close()
	cols, err := rows.Columns()
	require.NoError(t, err)
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		require.NoError(t, rows.Scan(ptrs...))
		row := map[string]any{}
		for i, col := range cols {
			row[col] = values[i]
		}
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	return out
}

func userVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var v int64
	require.NoError(t, db.QueryRow("PRAGMA user_version").Scan(&v))
	return v
}

func TestOpen(t *testing.T) {
	t.Run("new", func(t *testing.T) {
		tests := []struct {
			name string
			open func(t *testing.T) (*sql.DB, error)
		}{
			{name: "file", open: func(t *testing.T) (*sql.DB, error) {
				return cdb.Open(t.Context(), filepath.Join(t.TempDir(), "new.cdb"))
			}},
			{name: "memory", open: func(t *testing.T) (*sql.DB, error) { return cdb.OpenMemory(t.Context()) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db, err := tc.open(t)
				require.NoError(t, err)
				defer db.Close()
				require.Equal(t, cdb.Version, userVersion(t, db))
				require.NoError(t, cdb.Validate(t.Context(), db))
			})
		}
	})

	t.Run("baseline", func(t *testing.T) {
		db, path := baseline(t)
		before := map[string][]map[string]any{}
		for _, table := range tables {
			before[table] = dump(t, db, table)
		}
		require.NoError(t, cdb.Migrate(t.Context(), db))
		require.NoError(t, cdb.Migrate(t.Context(), db))
		for table, rows := range before {
			require.Equal(t, rows, dump(t, db, table), table)
		}
		ro, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		defer ro.Close()
		require.NoError(t, cdb.Validate(t.Context(), ro))
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
		}{
			{change: "PRAGMA user_version=0", name: "version 0"},
			{change: "PRAGMA user_version=2", name: "version 2"},
			{change: "PRAGMA user_version=999", name: "version 999"},
			{change: "ALTER TABLE tracks DROP COLUMN title", name: "dropped column"},
			{change: "UPDATE goose_db_version SET version_id=999 WHERE version_id=1", name: "migration mismatch"},
			{change: "DROP INDEX analyses_track_selected_unique", name: "dropped index"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE analyses SET uuid='' WHERE uuid='00000000-0000-7000-8000-000000001002'", name: "empty key"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE catalog_playlists SET parent_uuid='00000000-0000-7000-8000-00000000f002' WHERE uuid='00000000-0000-7000-8000-00000000f001'", name: "playlist cycle"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE catalog_playlists SET kind='folder' WHERE uuid='00000000-0000-7000-8000-00000000f002'", name: "folder entries"},
			{change: "DELETE FROM catalogs WHERE kind='main'", name: "no main catalog"},
			{change: "UPDATE cues SET cue_index=''", name: "empty child index"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db, path := baseline(t)
				_, err := db.Exec(tc.change)
				require.NoError(t, err)
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Error(t, cdb.Migrate(t.Context(), db))
				ro, err := cdb.OpenReadOnly(t.Context(), path)
				require.Error(t, err)
				require.Nil(t, ro)
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})
}

func TestBeats(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		tests := []struct {
			beats []cdb.Beat
			json  string
			name  string
		}{
			{beats: []cdb.Beat{}, json: "[]", name: "empty"},
			{beats: []cdb.Beat{{1, 12800, 0, 0}, {2, 12800, 468, 468750}}, json: "[[1,12800,0,0],[2,12800,468,468750]]", name: "two"},
			{beats: []cdb.Beat{{3, 12800, 937, 938100}}, json: "[[3,12800,937,938100]]", name: "fraction past a millisecond"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := cdb.EncodeBeats(tc.beats)
				require.NoError(t, err)
				require.Equal(t, tc.json, got)
				beats, err := cdb.DecodeBeats(got)
				require.NoError(t, err)
				require.Equal(t, tc.beats, beats)
			})
		}
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			json string
			name string
		}{
			{json: "", name: "empty"},
			{json: "null", name: "null"},
			{json: "{}", name: "object"},
			{json: "[[1,12800,0]]", name: "short"},
			{json: "[[1,12800,0,0,4]]", name: "long"},
			{json: "[[1,128.5,0,0]]", name: "float"},
			{json: "[[1,12800,469,468750]]", name: "negative fraction"},
			{json: "[[1,12800,469,534536]]", name: "fraction overflow"},
			{json: "[[0,12800,0,0]]", name: "beat number 0"},
			{json: "[[5,12800,0,0]]", name: "beat number 5"},
			{json: "[[1,65536,0,0]]", name: "bpm overflow"},
			{json: "[[1,12800,-1,-1000]]", name: "negative time"},
			{json: "[[1,12800,9223372036854775,9223372036854775807]]", name: "time overflow"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := cdb.DecodeBeats(tc.json)
				require.Error(t, err)
			})
		}
	})

	t.Run("encode rejects", func(t *testing.T) {
		_, err := cdb.EncodeBeats([]cdb.Beat{{1, 12800, 469, 468750}})
		require.Error(t, err)
	})

	t.Run("baseline", func(t *testing.T) {
		db, _ := baseline(t)
		var value string
		require.NoError(t, db.QueryRow("SELECT beats_json FROM beats WHERE analysis_uuid='00000000-0000-7000-8000-000000001001'").Scan(&value))
		beats, err := cdb.DecodeBeats(value)
		require.NoError(t, err)
		require.Equal(t, []cdb.Beat{{1, 12345, 0, 0}, {2, 12345, 486, 487026}}, beats)
	})
}

func TestTime(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		tests := []struct {
			json string
			name string
			ok   bool
		}{
			{json: `"2026-11-29T12:00:00.000Z"`, name: "timestamp", ok: true},
			{json: `null`, name: "null", ok: true},
			{json: `1`, name: "number"},
			{json: `"2026-11-29"`, name: "date"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var v cdb.Time
				err := json.Unmarshal([]byte(tc.json), &v)
				if tc.ok {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
				}
			})
		}
	})
}

func TestKeys(t *testing.T) {
	t.Run("from name", func(t *testing.T) {
		tests := []struct {
			name string
			want string
		}{
			{name: "Dm", want: "7A"},
			{name: "F#m", want: "11A"},
			{name: "Bb", want: "6B"},
			{name: "8A", want: "8A"},
			{name: "12b", want: "12B"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := cdb.KeyFromName(tc.name)
				require.True(t, ok)
				require.Equal(t, tc.want, got)
			})
		}
	})
}

func TestNewUUID(t *testing.T) {
	t.Run("v7", func(t *testing.T) {
		id, err := uuid.Parse(cdb.NewUUID())
		require.NoError(t, err)
		require.Equal(t, byte(7), id[6]>>4)
	})

	t.Run("main catalog", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		var s string
		require.NoError(t, db.QueryRow("SELECT uuid FROM catalogs WHERE kind='main'").Scan(&s))
		require.Equal(t, strings.ToLower(s), s)
		id, err := uuid.Parse(s)
		require.NoError(t, err)
		require.Equal(t, byte(7), id[6]>>4)
		require.Equal(t, byte(2), id[8]>>6)
	})
}
