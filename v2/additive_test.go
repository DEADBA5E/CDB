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
			require.NotEmpty(t, Change{detail: "x", kind: k}.String(), "change kind %d", k)
		}
	})

	t.Run("migrations", func(t *testing.T) {
		for i, m := range known[1:] {
			changes, err := additiveChanges(t.Context(), known[:i+1], m)
			require.NoError(t, err, "migration %d", m.minor)
			labels, worst := summarize(changes)
			t.Logf("%02d: %s -> %s", m.minor, strings.Join(labels, ", "), worst)
			require.Empty(t, breaking(changes), "migration %d", m.minor)
			require.Equal(t, MinorBump, worst, "migration %d", m.minor)
		}
	})

	t.Run("migrations need the version before", func(t *testing.T) {
		for i, m := range known {
			if m.minor < 2 {
				continue
			}
			changes, err := additiveChanges(t.Context(), known[:i-1], m)
			require.NoError(t, err, "migration %d", m.minor)
			require.Len(t, changes, 1, "migration %d", m.minor)
			require.Equal(t, migrationFailed, changes[0].kind, "migration %d", m.minor)
			if m.minor >= 3 {
				require.Contains(t, changes[0].detail, fmt.Sprintf("migration %02d needs version 2.%d", m.minor, m.minor-1))
			}
		}
	})

	t.Run("queries", func(t *testing.T) {
		latest := known[len(known)-1].minor
		want := queriesAt(t, known, latest, latest)
		for name, result := range want {
			require.NotEmpty(t, result.rows, "read query %s finds nothing in the fixture", name)
		}
		for level := range latest {
			got := queriesAt(t, known, level, latest)
			for _, name := range slices.Sorted(maps.Keys(want)) {
				require.Equal(t, want[name], got[name], "read query %s at version 2.%d", name, level)
			}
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
				t.Parallel()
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
			{name: "drop", up: "ALTER TABLE tracks DROP COLUMN comment;", want: []string{"column tracks.comment changed or missing", "table tracks: statement changed", "write query InsertTrack can't be prepared"}},
			{name: "rename", up: "ALTER TABLE tracks RENAME COLUMN comment TO note;", want: []string{"column tracks.comment changed or missing", "table tracks: statement changed"}},
			{name: "type change", up: fmt.Sprintf(rebuildArtists, "name BLOB, uuid TEXT NOT NULL PRIMARY KEY", "name, uuid"), want: []string{"column artists.name changed or missing", "column artists.name affinity changed from TEXT to BLOB", "rows changed", "older writer's row in artists reads back changed"}},
			{name: "collation change", up: fmt.Sprintf(rebuildArtists, "name TEXT COLLATE NOCASE, uuid TEXT NOT NULL PRIMARY KEY", "name, uuid"), want: []string{"column artists.name collation changed from BINARY to NOCASE", "table artists: statement changed"}},
			{name: "index collation change", up: "DROP INDEX tracks_album_uuid; CREATE INDEX tracks_album_uuid ON tracks(album_uuid COLLATE NOCASE);", want: []string{"index tracks_album_uuid collation changed from [BINARY] to [NOCASE]", "index tracks_album_uuid changed"}},
			{name: "not null without default", up: fmt.Sprintf(rebuildArtists, "name TEXT, uuid TEXT NOT NULL PRIMARY KEY, x TEXT NOT NULL", "name, uuid, ''"), want: []string{"new column artists.x is NOT NULL without a default", "older writer can't insert into artists"}},
			{name: "generated column", up: "ALTER TABLE tracks ADD COLUMN title_length INTEGER AS (length(title)) CHECK (title_length < 1000);", want: []string{"new column tracks.title_length is generated or hidden", "older writer can't insert into tracks"}},
			{name: "generated column on a new table", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, body TEXT, size INTEGER AS (length(body)));", want: []string{"new column notes.size is generated or hidden"}},
			{name: "unique index", up: "CREATE UNIQUE INDEX tracks_title ON tracks(title, uuid);", want: []string{"new unique or partial index tracks_title"}},
			{name: "expression index", up: "CREATE INDEX tracks_mood ON tracks(json_extract(comment, '$.mood'));", want: []string{"new index tracks_mood is on an expression", "older writer can't insert into tracks"}},
			{name: "partial index that can fail", up: "CREATE INDEX tracks_mood ON tracks(title) WHERE json_extract(comment, '$.mood') IS NOT NULL;", want: []string{"new unique or partial index tracks_mood", "older writer can't insert into tracks"}},
			{name: "table without rowids", up: "CREATE TABLE notes (uuid TEXT NOT NULL PRIMARY KEY) WITHOUT ROWID;", want: []string{"new table notes is WITHOUT ROWID"}},
			{name: "strict table", up: "CREATE TABLE notes (uuid TEXT NOT NULL PRIMARY KEY) STRICT;", want: []string{"new table notes is STRICT"}},
			{name: "trigger", up: "CREATE TRIGGER tracks_insert BEFORE INSERT ON tracks BEGIN SELECT RAISE(ABORT, 'no'); END;", want: []string{"new trigger tracks_insert", "older writer can't insert into tracks"}},
			{name: "trigger on some values", up: "CREATE TRIGGER tracks_tempo BEFORE INSERT ON tracks WHEN NEW.bpm_100 < 0 BEGIN SELECT RAISE(ABORT, 'negative tempo'); END;", want: []string{"new trigger tracks_tempo", "older writer can't insert into tracks"}},
			{name: "trigger that rewrites a value", up: "CREATE TRIGGER tracks_blank AFTER INSERT ON tracks WHEN NEW.title = '' BEGIN UPDATE tracks SET title = NULL WHERE rowid = NEW.rowid; END;", want: []string{"new trigger tracks_blank", "older writer's row in tracks reads back changed"}},
			{name: "update", up: "UPDATE tracks SET title = 'changed';", want: []string{"rows changed", "data of tracks changed"}},
			{name: "check in capitals", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR TITLE <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check in backticks", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR `Title` <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check on another column", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR track_number > 0);", want: []string{"added columns of tracks check existing column track_number"}},
			{name: "check on edge values", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NOT NULL OR rating BETWEEN 0 AND 100);", want: []string{"added columns of tracks check existing column rating", "older writer can't insert into tracks"}},
			{name: "check hidden from the text", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NOT NULL OR /*'*/ title <> '' /*'*/);", want: []string{"older writer can't insert into tracks"}},
			{name: "records another version", up: "INSERT INTO schema_versions (applied_at, minor) VALUES ('2026-12-27T00:00:00.000Z', 99)", want: []string{"cdb: schema_versions has minor version 99"}},
			{name: "major version", up: "PRAGMA user_version = 3;", want: []string{"pragma user_version changed"}},
			{name: "pragma", up: "PRAGMA application_id = 7;", want: []string{"pragma application_id changed"}},
			{name: "restrictive foreign key", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, track_uuid TEXT REFERENCES tracks(uuid));", want: []string{"foreign key of notes to tracks neither cascades nor sets null on delete"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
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

func summarize(changes []Change) (labels []string, worst Bump) {
	for _, c := range changes {
		labels = append(labels, c.String())
		worst = max(worst, c.Bump())
	}
	return labels, worst
}

func breaking(changes []Change) []string {
	var out []string
	for _, c := range changes {
		if c.Bump() != MinorBump {
			out = append(out, c.String())
		}
	}
	return out
}

// ! additiveChanges applies prior and the baseline fixture to an empty database, then next, and lists
// ! what next changes: what SQLite's catalog says changed, rows it wrote or changed, and writes an
// ! older program makes that fail. A migration that fails is the only change.
func additiveChanges(ctx context.Context, prior []migration, next migration) ([]Change, error) {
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
	plans, err := planRows(ctx, conn, before, prior)
	if err != nil {
		return nil, err
	}
	var changesBefore, changesAfter int64
	if err := conn.QueryRowContext(ctx, "SELECT total_changes()").Scan(&changesBefore); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, next.sql); err != nil {
		return []Change{{detail: err.Error(), kind: migrationFailed}}, nil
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
		changes = append(changes, Change{detail: err.Error(), kind: versionWrong})
	} else if minor != next.minor {
		changes = append(changes, Change{detail: fmt.Sprintf("records version %d.%d, not %d.%d", major, minor, Major, next.minor), kind: versionWrong})
	}
	if n := changesAfter - changesBefore; n != 1 {
		changes = append(changes, Change{detail: fmt.Sprint(n - 1), kind: rowsWritten})
	}
	dataAfter, err := readData(ctx, conn, before)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(data)) {
		if !slices.Equal(data[name], dataAfter[name]) {
			changes = append(changes, Change{kind: dataChanged, table: name})
		}
	}
	writes, err := checkRows(ctx, conn, before, after, plans)
	if err != nil {
		return nil, err
	}
	queries, err := prepareWrites(ctx, conn, prior[len(prior)-1].minor)
	return slices.Concat(changes, writes, queries), err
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
