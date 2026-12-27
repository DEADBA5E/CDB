package cdb

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const metaTable = "CREATE TABLE IF NOT EXISTS meta (id INTEGER PRIMARY KEY CHECK (id = 1), min_reader_level INTEGER NOT NULL DEFAULT 0);"

func TestAdditive(t *testing.T) {
	known, err := knownMigrations()
	require.NoError(t, err)

	t.Run("migrations", func(t *testing.T) {
		for i, m := range known[1:] {
			problems, err := additiveProblems(t.Context(), known[:i+1], m)
			require.NoError(t, err, "migration %d", m.version)
			require.Empty(t, problems, "migration %d", m.version)
		}
	})

	t.Run("accepts", func(t *testing.T) {
		tests := []struct {
			name string
			up   string
		}{
			{name: "raises the min reader level", up: metaTable + fmt.Sprintf("INSERT OR REPLACE INTO meta (id, min_reader_level) VALUES (1, %d);", known[len(known)-1].version+1)},
			{name: "cascading table", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, track_uuid TEXT REFERENCES tracks(uuid) ON DELETE CASCADE); CREATE INDEX notes_track ON notes(track_uuid);"},
			{name: "check on itself", up: "ALTER TABLE tracks ADD COLUMN note_count INTEGER CHECK (note_count IS NULL OR note_count >= 0);"},
			{name: "column names in strings", up: "ALTER TABLE tracks ADD COLUMN mood TEXT CHECK (mood IN ('title', 'key'));"},
			{name: "reference that sets null", up: "ALTER TABLE tracks ADD COLUMN label_uuid TEXT REFERENCES artists(uuid) ON DELETE SET NULL;"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				problems, err := additiveProblems(t.Context(), known, migration{up: tc.up, version: known[len(known)-1].version + 1})
				require.NoError(t, err)
				require.Empty(t, problems)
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
			{name: "type change", up: fmt.Sprintf(rebuildArtists, "name BLOB, uuid TEXT NOT NULL PRIMARY KEY", "name, uuid"), want: []string{"column artists.name changed or missing", "rows changed"}},
			{name: "not null without default", up: fmt.Sprintf(rebuildArtists, "name TEXT, uuid TEXT NOT NULL PRIMARY KEY, x TEXT NOT NULL", "name, uuid, ''"), want: []string{"new column artists.x is NOT NULL without a default", "older writer can't insert into artists"}},
			{name: "unique index", up: "CREATE UNIQUE INDEX tracks_title ON tracks(title, uuid);", want: []string{"new unique or partial index tracks_title"}},
			{name: "trigger", up: "CREATE TRIGGER tracks_insert BEFORE INSERT ON tracks BEGIN SELECT RAISE(ABORT, 'no'); END;", want: []string{"new trigger tracks_insert", "older writer can't insert into tracks"}},
			{name: "update", up: "UPDATE tracks SET title = 'changed';", want: []string{"rows changed", "data of tracks changed"}},
			{name: "check in capitals", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR TITLE <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check in backticks", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR `Title` <> '');", want: []string{"added columns of tracks check existing column title"}},
			{name: "check on another column", up: "ALTER TABLE tracks ADD COLUMN x INTEGER CHECK (x IS NULL OR track_number > 0);", want: []string{"added columns of tracks check existing column track_number"}},
			{name: "min reader above its own level", up: metaTable + "INSERT OR REPLACE INTO meta (id, min_reader_level) VALUES (1, 99);", want: []string{"min reader level 99 above the migration's own"}},
			{name: "pragma", up: "PRAGMA application_id = 7;", want: []string{"pragma application_id changed"}},
			{name: "restrictive foreign key", up: "CREATE TABLE notes (uuid TEXT PRIMARY KEY, track_uuid TEXT REFERENCES tracks(uuid));", want: []string{"foreign key of notes to tracks neither cascades nor sets null on delete"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				problems, err := additiveProblems(t.Context(), known, migration{up: tc.up, version: known[len(known)-1].version + 1})
				require.NoError(t, err)
				for _, want := range tc.want {
					require.True(t, slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, want) }), "want %q in %q", want, problems)
				}
			})
		}
	})
}

// ! additiveProblems applies prior and the baseline fixture to an empty database, then next, and lists
// ! every way next could break code that knows only prior: what SQLite's catalog says changed, rows it
// ! wrote or changed, and inserts naming only the prior columns that fail.
func additiveProblems(ctx context.Context, prior []migration, next migration) ([]string, error) {
	db, err := openMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	fixture, err := os.ReadFile("testdata/baseline/data.sql")
	if err != nil {
		return nil, err
	}
	for _, m := range prior {
		if _, err := conn.ExecContext(ctx, m.up); err != nil {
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
	readerBefore, err := MinReaderLevel(ctx, conn)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, next.up); err != nil {
		return []string{"migration failed: " + err.Error()}, nil
	}
	if err := conn.QueryRowContext(ctx, "SELECT total_changes()").Scan(&changesAfter); err != nil {
		return nil, err
	}
	after, err := readCatalog(ctx, conn)
	if err != nil {
		return nil, err
	}
	problems := before.compare(after)
	readerAfter, err := MinReaderLevel(ctx, conn)
	if err != nil {
		return nil, err
	}
	var allowed int64
	switch {
	case readerAfter < readerBefore:
		problems = append(problems, fmt.Sprintf("min reader level lowered from %d to %d", readerBefore, readerAfter))
	case readerAfter > next.version:
		problems = append(problems, fmt.Sprintf("min reader level %d above the migration's own %d", readerAfter, next.version))
	case readerAfter > readerBefore:
		allowed = 1
	}
	if changesAfter-changesBefore != allowed {
		problems = append(problems, fmt.Sprintf("rows changed: %d", changesAfter-changesBefore))
	}
	dataAfter, err := readData(ctx, conn, before)
	if err != nil {
		return nil, err
	}
	for _, table := range slices.Sorted(maps.Keys(data)) {
		if !slices.Equal(data[table], dataAfter[table]) {
			problems = append(problems, "data of "+table+" changed")
		}
	}
	writes, err := olderWrites(ctx, conn, before)
	return append(problems, writes...), err
}

type catalogColumn struct {
	defaulted, generated, notNull bool
	shape                         string
}

var checkedPragmas = []string{"application_id", "auto_vacuum", "encoding", "foreign_keys", "user_version"}

type catalog struct {
	columns     map[string]map[string]catalogColumn
	foreignKeys map[string]map[string]int
	indexes     map[string]map[string]string
	objects     map[string]string
	order       map[string][]string
	pragmas     map[string]string
	tables      map[string]string
}

func readCatalog(ctx context.Context, conn *sql.Conn) (catalog, error) {
	c := catalog{columns: map[string]map[string]catalogColumn{}, foreignKeys: map[string]map[string]int{}, indexes: map[string]map[string]string{}, objects: map[string]string{}, order: map[string][]string{}, pragmas: map[string]string{}, tables: map[string]string{}}
	for _, name := range checkedPragmas {
		values, err := queryStrings(ctx, conn, "PRAGMA "+name)
		if err != nil {
			return c, err
		}
		c.pragmas[name] = fmt.Sprint(values)
	}
	objects, err := queryStrings(ctx, conn, "SELECT type, name, coalesce(sql, '') FROM main.sqlite_schema WHERE name NOT LIKE 'sqlite_%'")
	if err != nil {
		return c, err
	}
	for _, o := range objects {
		c.objects[o[0]+" "+o[1]] = o[2]
	}
	tables, err := queryStrings(ctx, conn, "SELECT name, type, wr, strict FROM pragma_table_list WHERE schema = 'main' AND type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return c, err
	}
	for _, row := range tables {
		name := row[0]
		c.tables[name] = strings.Join(row[1:], "|")
		c.columns[name], c.indexes[name], c.foreignKeys[name] = map[string]catalogColumn{}, map[string]string{}, map[string]int{}
		columns, err := queryStrings(ctx, conn, `SELECT name, type || '|' || "notnull" || '|' || coalesce(dflt_value, 'NULL') || '|' || pk || '|' || hidden, "notnull", dflt_value IS NOT NULL, hidden > 1 FROM pragma_table_xinfo(?) ORDER BY cid`, name)
		if err != nil {
			return c, err
		}
		for _, col := range columns {
			c.columns[name][col[0]] = catalogColumn{defaulted: col[3] == "int64:1", generated: col[4] == "int64:1", notNull: col[2] == "int64:1", shape: col[1]}
			c.order[name] = append(c.order[name], col[0])
		}
		indexes, err := queryStrings(ctx, conn, `SELECT i.name, i."unique" || '|' || i.origin || '|' || i.partial || '|' || (SELECT group_concat(x.seqno || ':' || x.cid || ':' || coalesce(x.name, '') || ':' || x."desc" || ':' || x.coll || ':' || x."key", ',') FROM pragma_index_xinfo(i.name) x) FROM pragma_index_list(?) i`, name)
		if err != nil {
			return c, err
		}
		for _, index := range indexes {
			c.indexes[name][index[0]] = index[1]
		}
		keys, err := queryStrings(ctx, conn, `SELECT id, group_concat(seq || ':' || "table" || ':' || "from" || ':' || coalesce("to", '') || ':' || on_update || ':' || on_delete || ':' || "match", ',') FROM pragma_foreign_key_list(?) GROUP BY id`, name)
		if err != nil {
			return c, err
		}
		for _, key := range keys {
			c.foreignKeys[name][key[1]]++
		}
	}
	return c, nil
}

func (before catalog) compare(after catalog) []string {
	var problems []string
	for _, table := range slices.Sorted(maps.Keys(before.tables)) {
		if after.tables[table] != before.tables[table] {
			problems = append(problems, "table "+table+" changed or missing")
			continue
		}
		for _, column := range before.order[table] {
			if after.columns[table][column] != before.columns[table][column] {
				problems = append(problems, "column "+table+"."+column+" changed or missing")
			}
		}
		for _, name := range after.order[table] {
			if _, ok := before.columns[table][name]; !ok && after.columns[table][name].notNull && !after.columns[table][name].defaulted {
				problems = append(problems, "new column "+table+"."+name+" is NOT NULL without a default")
			}
		}
		for index, shape := range before.indexes[table] {
			if after.indexes[table][index] != shape {
				problems = append(problems, "index "+index+" changed or missing")
			}
		}
		for index, shape := range after.indexes[table] {
			parts := strings.Split(shape, "|")
			if _, ok := before.indexes[table][index]; !ok && (parts[0] == "1" || parts[2] == "1") {
				problems = append(problems, "new unique or partial index "+index)
			}
		}
		for key, n := range before.foreignKeys[table] {
			if after.foreignKeys[table][key] < n {
				problems = append(problems, "foreign keys of "+table+" changed")
			}
		}
		var added []string
		for _, name := range after.order[table] {
			if _, ok := before.columns[table][name]; !ok {
				added = append(added, name)
			}
		}
		inserted, ok := onlyAddsColumns(before.objects["table "+table], after.objects["table "+table], added)
		if !ok {
			problems = append(problems, "table "+table+": statement changed beyond added columns")
		}
		existing := map[string]bool{}
		for name := range before.columns[table] {
			existing[strings.ToLower(name)] = true
		}
		for _, name := range checked(inserted) {
			if existing[name] {
				problems = append(problems, "added columns of "+table+" check existing column "+name)
			}
		}
	}
	for _, object := range slices.Sorted(maps.Keys(after.objects)) {
		kind, name, _ := strings.Cut(object, " ")
		old, existed := before.objects[object]
		switch {
		case !existed && (kind == "trigger" || kind == "view"):
			problems = append(problems, "new "+kind+" "+name)
		case existed && kind != "table" && old != after.objects[object]:
			problems = append(problems, kind+" "+name+" changed")
		}
	}
	for object := range before.objects {
		if _, ok := after.objects[object]; !ok && !strings.HasPrefix(object, "table ") {
			problems = append(problems, object+" missing")
		}
	}
	for _, table := range slices.Sorted(maps.Keys(after.foreignKeys)) {
		for _, key := range slices.Sorted(maps.Keys(after.foreignKeys[table])) {
			if after.foreignKeys[table][key] <= before.foreignKeys[table][key] {
				continue
			}
			parts := strings.Split(strings.Split(key, ",")[0], ":")
			parent, onDelete := parts[1], parts[5]
			if _, existing := before.tables[parent]; existing && onDelete != "CASCADE" && onDelete != "SET NULL" {
				problems = append(problems, "foreign key of "+table+" to "+parent+" neither cascades nor sets null on delete")
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(before.pragmas)) {
		if after.pragmas[name] != before.pragmas[name] {
			problems = append(problems, "pragma "+name+" changed")
		}
	}
	return problems
}

// ! onlyAddsColumns reports whether after is before with one run of text inserted that starts with a
// ! comma and the first added column, which is how ALTER TABLE ADD COLUMN rewrites a stored statement.
func onlyAddsColumns(before, after string, added []string) (inserted string, ok bool) {
	if before == after {
		return "", len(added) == 0
	}
	if len(added) == 0 || len(after) <= len(before) {
		return "", false
	}
	prefix := 0
	for prefix < len(before) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	if prefix+suffix != len(before) {
		return "", false
	}
	inserted = strings.TrimLeft(strings.TrimPrefix(after[prefix:len(after)-suffix], ","), " \n\t")
	return inserted, strings.HasPrefix(inserted, added[0]+" ") || strings.HasPrefix(inserted, `"`+added[0]+`" `)
}

var (
	identifier = regexp.MustCompile("\"(?:[^\"]|\"\")*\"|`(?:[^`]|``)*`|\\[[^\\]]*\\]|[A-Za-z_][A-Za-z0-9_]*")
	literal    = regexp.MustCompile(`'(?:[^']|'')*'`)
)

// ! checked lists the identifiers inside the CHECK constraints of definitions, the column
// ! definitions an ALTER TABLE added, unquoted and lowercased, leaving string literals out.
func checked(definitions string) []string {
	definitions = literal.ReplaceAllString(definitions, "''")
	var out []string
	for {
		at := strings.Index(strings.ToUpper(definitions), "CHECK")
		if at < 0 {
			return out
		}
		rest := strings.TrimLeft(definitions[at+len("CHECK"):], " \n\t")
		if !strings.HasPrefix(rest, "(") {
			definitions = rest
			continue
		}
		depth, end := 0, len(rest)
		for i, r := range rest {
			if r == '(' {
				depth++
			}
			if r == ')' {
				depth--
			}
			if depth == 0 {
				end = i
				break
			}
		}
		for _, name := range identifier.FindAllString(rest[:end], -1) {
			if quote := name[:1]; quote == `"` || quote == "`" || quote == "[" {
				name = strings.ReplaceAll(name[1:len(name)-1], quote+quote, quote)
			}
			out = append(out, strings.ToLower(name))
		}
		definitions = rest[end:]
	}
}

// ! readData leaves out meta, the one table a migration may write to, to raise the file's min reader
// ! level.
func readData(ctx context.Context, conn *sql.Conn, c catalog) (map[string][]string, error) {
	out := map[string][]string{}
	for table, columns := range c.order {
		if table == "meta" {
			continue
		}
		quoted := make([]string, len(columns))
		positions := make([]string, len(columns))
		for i, column := range columns {
			quoted[i], positions[i] = sqlIdent(column), fmt.Sprint(i+1)
		}
		rows, err := queryStrings(ctx, conn, "SELECT "+strings.Join(quoted, ", ")+" FROM "+sqlIdent(table)+" ORDER BY "+strings.Join(positions, ", "))
		if err != nil {
			out[table] = []string{"unreadable: " + err.Error()}
			continue
		}
		for _, row := range rows {
			out[table] = append(out[table], strings.Join(row, "\x00"))
		}
	}
	return out, nil
}

// ! olderWrites replaces one row of each table with an insert that names only the columns in c, as a
// ! writer that knows only c does, and rolls it back. Foreign keys are off so the delete cascades nowhere.
func olderWrites(ctx context.Context, conn *sql.Conn, c catalog) ([]string, error) {
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return nil, err
	}
	var problems []string
	for _, table := range slices.Sorted(maps.Keys(c.order)) {
		columns := slices.DeleteFunc(slices.Clone(c.order[table]), func(name string) bool { return c.columns[table][name].generated })
		quoted := make([]string, len(columns))
		for i, column := range columns {
			quoted[i] = sqlIdent(column)
		}
		values := make([]any, len(columns)+1)
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		err := conn.QueryRowContext(ctx, "SELECT rowid, "+strings.Join(quoted, ", ")+" FROM "+sqlIdent(table)+" LIMIT 1").Scan(pointers...)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			problems = append(problems, "older writer can't read "+table+": "+err.Error())
			continue
		}
		if _, err := conn.ExecContext(ctx, "SAVEPOINT older"); err != nil {
			return nil, err
		}
		_, err = conn.ExecContext(ctx, "DELETE FROM "+sqlIdent(table)+" WHERE rowid = ?", values[0])
		if err == nil {
			_, err = conn.ExecContext(ctx, "INSERT INTO "+sqlIdent(table)+" ("+strings.Join(quoted, ", ")+") VALUES ("+strings.TrimSuffix(strings.Repeat("?, ", len(columns)), ", ")+")", values[1:]...)
		}
		if err != nil {
			problems = append(problems, "older writer can't insert into "+table+": "+err.Error())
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
