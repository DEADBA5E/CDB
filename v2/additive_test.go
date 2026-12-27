package v2

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/stretchr/testify/require"
)

func TestAdditive(t *testing.T) {
	known, err := migrations()
	require.NoError(t, err)
	next := int64(len(known))
	stamp := fmt.Sprintf("; INSERT INTO schema_versions (applied_at, minor) VALUES ('2026-12-27T00:00:00.000Z', %d);", next)

	t.Run("classifies every change", func(t *testing.T) {
		for k := range changeKinds {
			require.NotEqual(t, unclassified, k.bump(), "change kind %d", k)
			require.NotEmpty(t, change{detail: "x", kind: k}.String(), "change kind %d", k)
		}
	})

	t.Run("migrations", func(t *testing.T) {
		for i, m := range known[1:] {
			changes, err := additiveChanges(t.Context(), known[:i+1], m)
			require.NoError(t, err, "migration %d", m.minor)
			labels, worst := summarize(changes)
			t.Logf("%02d: %s -> %s", m.minor, strings.Join(labels, ", "), worst)
			require.Empty(t, breaking(changes), "migration %d", m.minor)
			require.Equal(t, minorBump, worst, "migration %d", m.minor)
		}
	})

	t.Run("accepts", func(t *testing.T) {
		tests := []struct {
			name string
			up   string
		}{
			{name: "cascading table", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, track_uuid TEXT REFERENCES tracks(uuid) ON DELETE CASCADE); CREATE INDEX notes_track ON notes(track_uuid);"},
			{name: "check on itself", up: "ALTER TABLE tracks ADD COLUMN note_count INTEGER CHECK (note_count IS NULL OR note_count >= 0);"},
			{name: "column names in strings", up: "ALTER TABLE tracks ADD COLUMN mood TEXT CHECK (mood IN ('title', 'key'));"},
			{name: "reference that sets null", up: "ALTER TABLE tracks ADD COLUMN label_uuid TEXT REFERENCES artists(uuid) ON DELETE SET NULL;"},
			{name: "plain index", up: "CREATE INDEX tracks_title ON tracks(title);"},
			{name: "nullable column", up: "ALTER TABLE tracks ADD COLUMN mood TEXT;"},
			{name: "column with a default", up: "ALTER TABLE tracks ADD COLUMN synced INTEGER NOT NULL DEFAULT 0;"},
			{name: "new column with a collation", up: "ALTER TABLE tracks ADD COLUMN sort_title TEXT COLLATE NOCASE;"},
			{name: "unique index on a new table", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, body TEXT); CREATE UNIQUE INDEX notes_body ON notes(body);"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				changes, err := additiveChanges(t.Context(), known, migration{minor: next, sql: tc.up + stamp})
				require.NoError(t, err)
				require.Empty(t, breaking(changes))
			})
		}
	})

	t.Run("rejects", func(t *testing.T) {
		const rebuildArtists = "PRAGMA foreign_keys=OFF; CREATE TABLE artists_new (%s); INSERT INTO artists_new SELECT %s FROM artists; DROP TABLE artists; ALTER TABLE artists_new RENAME TO artists;"
		tests := []struct {
			name string
			up   string
			want []string
		}{
			{name: "drop", up: "ALTER TABLE tracks DROP COLUMN comment;", want: []string{"column tracks.comment changed or missing", "table tracks: statement changed"}},
			{name: "rename", up: "ALTER TABLE tracks RENAME COLUMN comment TO note;", want: []string{"column tracks.comment changed or missing", "table tracks: statement changed"}},
			{name: "type change", up: fmt.Sprintf(rebuildArtists, "name BLOB, uuid TEXT NOT NULL PRIMARY KEY", "name, uuid"), want: []string{"column artists.name changed or missing", "column artists.name affinity changed from TEXT to BLOB", "rows changed"}},
			{name: "collation change", up: fmt.Sprintf(rebuildArtists, "name TEXT COLLATE NOCASE, uuid TEXT NOT NULL PRIMARY KEY", "name, uuid"), want: []string{"column artists.name collation changed from BINARY to NOCASE", "table artists: statement changed"}},
			{name: "index collation change", up: "DROP INDEX tracks_album_uuid; CREATE INDEX tracks_album_uuid ON tracks(album_uuid COLLATE NOCASE);", want: []string{"index tracks_album_uuid collation changed from [BINARY] to [NOCASE]", "index tracks_album_uuid changed"}},
			{name: "not null without default", up: fmt.Sprintf(rebuildArtists, "name TEXT, uuid TEXT NOT NULL PRIMARY KEY, x TEXT NOT NULL", "name, uuid, ''"), want: []string{"new column artists.x is NOT NULL without a default", "older writer can't insert into artists"}},
			{name: "generated column", up: "ALTER TABLE tracks ADD COLUMN title_length INTEGER AS (length(title));", want: []string{"new column tracks.title_length is generated or hidden"}},
			{name: "generated column on a new table", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, body TEXT, size INTEGER AS (length(body)));", want: []string{"new column notes.size is generated or hidden"}},
			{name: "unique index", up: "CREATE UNIQUE INDEX tracks_title ON tracks(title, uuid);", want: []string{"new unique or partial index tracks_title"}},
			{name: "expression index", up: "CREATE INDEX tracks_mood ON tracks(json_extract(comment, '$.mood'));", want: []string{"new index tracks_mood is on an expression"}},
			{name: "table without rowids", up: "CREATE TABLE notes (uuid TEXT NOT NULL PRIMARY KEY) WITHOUT ROWID;", want: []string{"new table notes is WITHOUT ROWID"}},
			{name: "strict table", up: "CREATE TABLE notes (uuid TEXT NOT NULL PRIMARY KEY) STRICT;", want: []string{"new table notes is STRICT"}},
			{name: "trigger", up: "CREATE TRIGGER tracks_insert BEFORE INSERT ON tracks BEGIN SELECT RAISE(ABORT, 'no'); END;", want: []string{"new trigger tracks_insert", "older writer can't insert into tracks"}},
			{name: "update", up: "UPDATE tracks SET title = 'changed';", want: []string{"rows changed", "data of tracks changed"}},
			{name: "check in capitals", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR TITLE <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check in backticks", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR `Title` <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check on another column", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR track_number > 0);", want: []string{"added columns of tracks check existing column track_number"}},
			{name: "records another version", up: "INSERT INTO schema_versions (applied_at, minor) VALUES ('2026-12-27T00:00:00.000Z', 99)", want: []string{"cdb: schema_versions has minor version 99"}},
			{name: "major version", up: "PRAGMA user_version = 3;", want: []string{"pragma user_version changed"}},
			{name: "pragma", up: "PRAGMA application_id = 7;", want: []string{"pragma application_id changed"}},
			{name: "restrictive foreign key", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, track_uuid TEXT REFERENCES tracks(uuid));", want: []string{"foreign key of notes to tracks neither cascades nor sets null on delete"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				changes, err := additiveChanges(t.Context(), known, migration{minor: next, sql: tc.up + stamp})
				require.NoError(t, err)
				problems := breaking(changes)
				for _, want := range tc.want {
					require.True(t, slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, want) }), "want %q in %q", want, problems)
				}
			})
		}
	})
}

// ! additiveChanges applies prior and the baseline fixture to an empty database, then next, and lists
// ! what next changes: what SQLite's catalog says changed, rows it wrote or changed, and writes an
// ! older program makes that fail. A migration that fails is the only change.
func additiveChanges(ctx context.Context, prior []migration, next migration) ([]change, error) {
	db, err := cdbfile.OpenMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	fixture, err := os.ReadFile("../testdata/baseline/data.sql")
	if err != nil {
		return nil, err
	}
	for _, m := range prior {
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			return nil, err
		}
	}
	if _, err := conn.ExecContext(ctx, string(fixture)); err != nil {
		return nil, err
	}
	before, err := readCatalog(ctx, conn)
	if err != nil {
		return nil, err
	}
	data, err := readData(ctx, conn, before)
	if err != nil {
		return nil, err
	}
	var changesBefore, changesAfter int64
	if err := conn.QueryRowContext(ctx, "SELECT total_changes()").Scan(&changesBefore); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, next.sql); err != nil {
		return []change{{detail: err.Error(), kind: migrationFailed}}, nil
	}
	if err := conn.QueryRowContext(ctx, "SELECT total_changes()").Scan(&changesAfter); err != nil {
		return nil, err
	}
	after, err := readCatalog(ctx, conn)
	if err != nil {
		return nil, err
	}
	changes := before.diff(after)
	major, minor, err := cdbfile.Version(ctx, conn)
	if err != nil {
		changes = append(changes, change{detail: err.Error(), kind: versionWrong})
	} else if minor != next.minor {
		changes = append(changes, change{detail: fmt.Sprintf("records version %d.%d, not %d.%d", major, minor, Major, next.minor), kind: versionWrong})
	}
	if n := changesAfter - changesBefore; n != 1 {
		changes = append(changes, change{detail: fmt.Sprint(n - 1), kind: rowsWritten})
	}
	dataAfter, err := readData(ctx, conn, before)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(data)) {
		if !slices.Equal(data[name], dataAfter[name]) {
			changes = append(changes, change{kind: dataChanged, table: name})
		}
	}
	writes, err := olderWrites(ctx, conn, before)
	return append(changes, writes...), err
}

// ! readData leaves out schema_versions, the one table a migration writes to.
func readData(ctx context.Context, conn *sql.Conn, c catalog) (map[tableName][]string, error) {
	out := map[tableName][]string{}
	for name, t := range c.tables {
		if name == "schema_versions" {
			continue
		}
		quoted := make([]string, len(t.columns))
		positions := make([]string, len(t.columns))
		for i, col := range t.columns {
			quoted[i], positions[i] = cdbfile.Ident(string(col.name)), fmt.Sprint(i+1)
		}
		rows, err := queryStrings(ctx, conn, "SELECT "+strings.Join(quoted, ", ")+" FROM "+cdbfile.Ident(string(name))+" ORDER BY "+strings.Join(positions, ", "))
		if err != nil {
			out[name] = []string{"unreadable: " + err.Error()}
			continue
		}
		for _, row := range rows {
			out[name] = append(out[name], strings.Join(row, "\x00"))
		}
	}
	return out, nil
}

// ! olderWrites replaces one row of each table with an insert that names only the columns in c, as a
// ! writer that knows only c does, and rolls it back. Foreign keys are off so the delete cascades nowhere.
func olderWrites(ctx context.Context, conn *sql.Conn, c catalog) ([]change, error) {
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return nil, err
	}
	var problems []change
	for _, name := range slices.Sorted(maps.Keys(c.tables)) {
		table := string(name)
		columns := c.tables[name].writable()
		quoted := make([]string, len(columns))
		for i, col := range columns {
			quoted[i] = cdbfile.Ident(string(col.name))
		}
		values := make([]any, len(columns)+1)
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		err := conn.QueryRowContext(ctx, "SELECT rowid, "+strings.Join(quoted, ", ")+" FROM "+cdbfile.Ident(table)+" LIMIT 1").Scan(pointers...)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			problems = append(problems, change{detail: "reading: " + err.Error(), kind: olderWriteFails, table: name})
			continue
		}
		if _, err := conn.ExecContext(ctx, "SAVEPOINT older"); err != nil {
			return nil, err
		}
		_, err = conn.ExecContext(ctx, "DELETE FROM "+cdbfile.Ident(table)+" WHERE rowid = ?", values[0])
		if err == nil {
			_, err = conn.ExecContext(ctx, "INSERT INTO "+cdbfile.Ident(table)+" ("+strings.Join(quoted, ", ")+") VALUES ("+strings.TrimSuffix(strings.Repeat("?, ", len(columns)), ", ")+")", values[1:]...)
		}
		if err != nil {
			problems = append(problems, change{detail: err.Error(), kind: olderWriteFails, table: name})
		}
		if _, err := conn.ExecContext(ctx, "ROLLBACK TO older; RELEASE older"); err != nil {
			return nil, err
		}
	}
	return problems, nil
}

func queryStrings(ctx context.Context, conn *sql.Conn, query string, args ...any) ([][]string, error) {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out [][]string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make([]string, len(columns))
		for i, v := range values {
			row[i] = fmt.Sprintf("%T:%v", v, v)
			if s, ok := v.(string); ok {
				row[i] = s
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
