package v2

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
)

type (
	tableName  string
	columnName string
	objectName string
	declType   string
	affinity   string
	collation  string
)

const (
	blobAffinity    affinity = "BLOB"
	integerAffinity affinity = "INTEGER"
	numericAffinity affinity = "NUMERIC"
	realAffinity    affinity = "REAL"
	textAffinity    affinity = "TEXT"
)

// ! affinity applies the rules of https://sqlite.org/datatype3.html#determination_of_column_affinity in
// ! their order.
func (t declType) affinity() affinity {
	upper := strings.ToUpper(string(t))
	switch {
	case strings.Contains(upper, "INT"):
		return integerAffinity
	case strings.Contains(upper, "CHAR"), strings.Contains(upper, "CLOB"), strings.Contains(upper, "TEXT"):
		return textAffinity
	case strings.Contains(upper, "BLOB"), upper == "":
		return blobAffinity
	case strings.Contains(upper, "REAL"), strings.Contains(upper, "FLOA"), strings.Contains(upper, "DOUB"):
		return realAffinity
	}
	return numericAffinity
}

type column struct {
	collation  collation
	declared   declType
	defaultSQL string
	hidden     int
	name       columnName
	notNull    bool
	pk         int
}

func (c column) hasDefault() bool { return c.defaultSQL != "" }

func (c column) shape() string {
	return fmt.Sprintf("%s|%t|%s|%d|%d", c.declared, c.notNull, c.defaultSQL, c.pk, c.hidden)
}

func (c column) label() string {
	s := string(c.declared) + " NULL"
	if c.notNull {
		s = string(c.declared) + " NOT NULL"
	}
	if c.hasDefault() {
		s += " DEFAULT " + c.defaultSQL
	}
	return s
}

type index struct {
	collations                 []collation
	created                    bool
	expressed, partial, unique bool
	keys                       []columnName
	name                       objectName
	shape                      string
}

type foreignKey struct {
	from, to []columnName
	onDelete string
	parent   tableName
	shape    string
}

type table struct {
	columns      []column
	foreignKeys  []foreignKey
	indexes      map[objectName]index
	name         tableName
	sql          string
	strict       bool
	withoutRowid bool
}

func (t table) column(name columnName) (column, bool) {
	i := slices.IndexFunc(t.columns, func(c column) bool { return c.name == name })
	if i < 0 {
		return column{}, false
	}
	return t.columns[i], true
}

// ! writable lists the columns an INSERT can name, which leaves out generated ones.
func (t table) writable() []column {
	return slices.DeleteFunc(slices.Clone(t.columns), func(c column) bool { return c.hidden != 0 })
}

// ! uniqueKeys lists the column sets SQLite keeps unique: the primary key and every unique index.
func (t table) uniqueKeys() [][]columnName {
	var pk []column
	for _, c := range t.columns {
		if c.pk > 0 {
			pk = append(pk, c)
		}
	}
	slices.SortFunc(pk, func(a, b column) int { return a.pk - b.pk })
	var keys [][]columnName
	if len(pk) > 0 {
		names := make([]columnName, len(pk))
		for i, c := range pk {
			names[i] = c.name
		}
		keys = append(keys, names)
	}
	for _, name := range slices.Sorted(maps.Keys(t.indexes)) {
		if i := t.indexes[name]; i.unique && !i.expressed && !slices.ContainsFunc(keys, func(k []columnName) bool { return slices.Equal(k, i.keys) }) {
			keys = append(keys, i.keys)
		}
	}
	return keys
}

var checkedPragmas = []string{"application_id", "auto_vacuum", "encoding", "foreign_keys", "user_version"}

type catalog struct {
	objects map[string]string
	pragmas map[string]string
	tables  map[tableName]table
}

func eachRow(ctx context.Context, conn *sql.Conn, query string, args []any, scan func(*sql.Rows) error) error {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func readCatalog(ctx context.Context, conn *sql.Conn) (catalog, error) {
	c := catalog{objects: map[string]string{}, pragmas: map[string]string{}, tables: map[tableName]table{}}
	for _, name := range checkedPragmas {
		values, err := queryStrings(ctx, conn, "PRAGMA "+name)
		if err != nil {
			return c, err
		}
		c.pragmas[name] = fmt.Sprint(values)
	}
	err := eachRow(ctx, conn, "SELECT type, name, coalesce(sql, '') FROM main.sqlite_schema WHERE name NOT LIKE 'sqlite_%'", nil, func(rows *sql.Rows) error {
		var kind, name, statement string
		err := rows.Scan(&kind, &name, &statement)
		c.objects[kind+" "+name] = statement
		return err
	})
	if err != nil {
		return c, err
	}
	err = eachRow(ctx, conn, "SELECT name, wr, strict FROM pragma_table_list WHERE schema = 'main' AND type = 'table' AND name NOT LIKE 'sqlite_%'", nil, func(rows *sql.Rows) error {
		var t table
		err := rows.Scan(&t.name, &t.withoutRowid, &t.strict)
		t.sql = c.objects["table "+string(t.name)]
		c.tables[t.name] = t
		return err
	})
	if err != nil {
		return c, err
	}
	for name, t := range c.tables {
		if t, err = readTable(ctx, conn, t); err != nil {
			return c, err
		}
		c.tables[name] = t
	}
	return c, readCollations(ctx, conn, c)
}

func readTable(ctx context.Context, conn *sql.Conn, t table) (table, error) {
	err := eachRow(ctx, conn, `SELECT name, type, "notnull", coalesce(dflt_value, ''), pk, hidden FROM pragma_table_xinfo(?) ORDER BY cid`, []any{t.name}, func(rows *sql.Rows) error {
		var c column
		err := rows.Scan(&c.name, &c.declared, &c.notNull, &c.defaultSQL, &c.pk, &c.hidden)
		t.columns = append(t.columns, c)
		return err
	})
	if err != nil {
		return t, err
	}
	t.indexes = map[objectName]index{}
	var names []index
	err = eachRow(ctx, conn, `SELECT name, "unique", origin = 'c', partial FROM pragma_index_list(?)`, []any{t.name}, func(rows *sql.Rows) error {
		var i index
		err := rows.Scan(&i.name, &i.unique, &i.created, &i.partial)
		names = append(names, i)
		return err
	})
	if err != nil {
		return t, err
	}
	for _, i := range names {
		var shape []string
		err := eachRow(ctx, conn, `SELECT seqno, cid, coalesce(name, ''), "desc", coll, "key" FROM pragma_index_xinfo(?)`, []any{i.name}, func(rows *sql.Rows) error {
			var seqno, cid int
			var name, coll string
			var desc, key bool
			err := rows.Scan(&seqno, &cid, &name, &desc, &coll, &key)
			shape = append(shape, fmt.Sprintf("%d:%d:%s:%t:%s:%t", seqno, cid, name, desc, coll, key))
			if key {
				i.keys = append(i.keys, columnName(name))
				i.collations = append(i.collations, collation(coll))
				i.expressed = i.expressed || cid == -2
			}
			return err
		})
		if err != nil {
			return t, err
		}
		i.shape = fmt.Sprintf("%t|%t|%t|%s", i.unique, i.created, i.partial, strings.Join(shape, ","))
		t.indexes[i.name] = i
	}
	keys := map[int]*foreignKey{}
	var ids []int
	err = eachRow(ctx, conn, `SELECT id, "table", "from", coalesce("to", ''), on_update, on_delete, "match" FROM pragma_foreign_key_list(?) ORDER BY id, seq`, []any{t.name}, func(rows *sql.Rows) error {
		var id int
		var parent, from, to, onUpdate, onDelete, match string
		if err := rows.Scan(&id, &parent, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return err
		}
		k, ok := keys[id]
		if !ok {
			k = &foreignKey{onDelete: onDelete, parent: tableName(parent), shape: parent + ":" + onUpdate + ":" + onDelete + ":" + match}
			keys[id] = k
			ids = append(ids, id)
		}
		k.from = append(k.from, columnName(from))
		if to != "" {
			k.to = append(k.to, columnName(to))
		}
		k.shape += ":" + from + ">" + to
		return nil
	})
	for _, id := range ids {
		t.foreignKeys = append(t.foreignKeys, *keys[id])
	}
	return t, err
}

// ! readCollations takes each column's collation from an index SQLite builds on every column and then
// ! rolls back, since an index column inherits the collation its table column declares.
func readCollations(ctx context.Context, conn *sql.Conn, c catalog) error {
	if _, err := conn.ExecContext(ctx, "SAVEPOINT collations"); err != nil {
		return err
	}
	err := func() error {
		for name, t := range c.tables {
			quoted := make([]string, len(t.columns))
			for i, col := range t.columns {
				quoted[i] = cdbfile.Ident(string(col.name))
			}
			probe := "additive_probe_" + string(name)
			if _, err := conn.ExecContext(ctx, "CREATE INDEX main."+cdbfile.Ident(probe)+" ON "+cdbfile.Ident(string(name))+" ("+strings.Join(quoted, ", ")+")"); err != nil {
				return err
			}
			i := 0
			err := eachRow(ctx, conn, "SELECT coll FROM pragma_index_xinfo(?) WHERE key ORDER BY seqno", []any{probe}, func(rows *sql.Rows) error {
				err := rows.Scan(&t.columns[i].collation)
				i++
				return err
			})
			if err != nil {
				return err
			}
		}
		return nil
	}()
	_, rollback := conn.ExecContext(ctx, "ROLLBACK TO collations; RELEASE collations")
	if err != nil {
		return err
	}
	return rollback
}

type bump int

const (
	unclassified bump = iota
	minorBump
	majorBump
)

func (b bump) String() string {
	switch b {
	case minorBump:
		return "minor"
	case majorBump:
		return "major"
	}
	return "unclassified"
}

type changeKind int

const (
	tableAdded changeKind = iota
	columnAdded
	indexAdded
	tableChanged
	rowidChanged
	strictChanged
	statementChanged
	columnChanged
	affinityChanged
	collationChanged
	generatedColumnAdded
	notNullColumnAdded
	checksExistingColumn
	indexChanged
	indexCollationChanged
	uniqueIndexAdded
	expressionIndexAdded
	foreignKeysChanged
	restrictiveForeignKey
	rowidlessTableAdded
	strictTableAdded
	triggerAdded
	viewAdded
	objectChanged
	objectMissing
	pragmaChanged
	migrationFailed
	versionWrong
	rowsWritten
	dataChanged
	olderWriteFails
	olderReadBackChanged
	newerWriteFails
	newerReadBackChanged
	writeQueryFails
	changeKinds
)

// ! bump is the version a change needs by the rules of doc/versions.md: a minor version only adds
// ! tables, plain indexes, and columns that are nullable or have a default.
func (k changeKind) bump() bump {
	switch k {
	case tableAdded, columnAdded, indexAdded:
		return minorBump
	case tableChanged, rowidChanged, strictChanged, statementChanged, columnChanged, affinityChanged,
		collationChanged, generatedColumnAdded, notNullColumnAdded, checksExistingColumn, indexChanged,
		indexCollationChanged, uniqueIndexAdded, expressionIndexAdded, foreignKeysChanged, restrictiveForeignKey,
		rowidlessTableAdded, strictTableAdded, triggerAdded, viewAdded, objectChanged, objectMissing,
		pragmaChanged, migrationFailed, versionWrong, rowsWritten, dataChanged, olderWriteFails,
		olderReadBackChanged, newerWriteFails, newerReadBackChanged, writeQueryFails:
		return majorBump
	}
	return unclassified
}

type change struct {
	column   column
	detail   string
	from, to string
	kind     changeKind
	object   objectName
	table    tableName
}

func (c change) String() string {
	at := string(c.table) + "." + string(c.column.name)
	switch c.kind {
	case tableAdded:
		return "+table " + string(c.table)
	case columnAdded:
		return "+" + at + " " + c.column.label()
	case indexAdded:
		return "+index " + string(c.object)
	case tableChanged:
		return "table " + string(c.table) + " changed or missing"
	case rowidChanged:
		return "table " + string(c.table) + " changed WITHOUT ROWID"
	case strictChanged:
		return "table " + string(c.table) + " changed STRICT"
	case statementChanged:
		return "table " + string(c.table) + ": statement changed beyond added columns"
	case columnChanged:
		return "column " + at + " changed or missing"
	case affinityChanged:
		return "column " + at + " affinity changed from " + c.from + " to " + c.to
	case collationChanged:
		return "column " + at + " collation changed from " + c.from + " to " + c.to
	case generatedColumnAdded:
		return "new column " + at + " is generated or hidden"
	case notNullColumnAdded:
		return "new column " + at + " is NOT NULL without a default"
	case checksExistingColumn:
		return "added columns of " + string(c.table) + " check existing column " + string(c.column.name)
	case indexChanged:
		return "index " + string(c.object) + " changed or missing"
	case indexCollationChanged:
		return "index " + string(c.object) + " collation changed from " + c.from + " to " + c.to
	case uniqueIndexAdded:
		return "new unique or partial index " + string(c.object)
	case expressionIndexAdded:
		return "new index " + string(c.object) + " is on an expression"
	case foreignKeysChanged:
		return "foreign keys of " + string(c.table) + " changed"
	case restrictiveForeignKey:
		return "foreign key of " + string(c.table) + " to " + c.to + " neither cascades nor sets null on delete"
	case rowidlessTableAdded:
		return "new table " + string(c.table) + " is WITHOUT ROWID"
	case strictTableAdded:
		return "new table " + string(c.table) + " is STRICT"
	case triggerAdded:
		return "new trigger " + string(c.object)
	case viewAdded:
		return "new view " + string(c.object)
	case objectChanged:
		return c.detail + " " + string(c.object) + " changed"
	case objectMissing:
		return c.detail + " " + string(c.object) + " missing"
	case pragmaChanged:
		return "pragma " + string(c.object) + " changed"
	case migrationFailed:
		return "migration failed: " + c.detail
	case versionWrong:
		return c.detail
	case rowsWritten:
		return "rows changed: " + c.detail + " besides its version"
	case dataChanged:
		return "data of " + string(c.table) + " changed"
	case olderWriteFails:
		return "older writer can't insert into " + string(c.table) + " " + c.detail
	case olderReadBackChanged:
		return "older writer's row in " + string(c.table) + " reads back changed: " + c.detail
	case newerWriteFails:
		return "newer writer can't insert into " + string(c.table) + " with its new columns as older files show them " + c.detail
	case newerReadBackChanged:
		return "newer writer's row in " + string(c.table) + " reads back changed through the older columns: " + c.detail
	case writeQueryFails:
		return "write query " + string(c.object) + " can't be prepared: " + c.detail
	case changeKinds:
	}
	return ""
}

func summarize(changes []change) (labels []string, worst bump) {
	for _, c := range changes {
		labels = append(labels, c.String())
		worst = max(worst, c.kind.bump())
	}
	return labels, worst
}

func breaking(changes []change) []string {
	var out []string
	for _, c := range changes {
		if c.kind.bump() != minorBump {
			out = append(out, c.String())
		}
	}
	return out
}

func (before catalog) diff(after catalog) []change {
	var changes []change
	add := func(c change) { changes = append(changes, c) }
	for _, name := range slices.Sorted(maps.Keys(before.tables)) {
		old := before.tables[name]
		cur, ok := after.tables[name]
		if !ok {
			add(change{kind: tableChanged, table: name})
			continue
		}
		if old.withoutRowid != cur.withoutRowid {
			add(change{kind: rowidChanged, table: name})
		}
		if old.strict != cur.strict {
			add(change{kind: strictChanged, table: name})
		}
		for _, col := range old.columns {
			now, ok := cur.column(col.name)
			if !ok || now.shape() != col.shape() {
				add(change{column: col, kind: columnChanged, table: name})
			}
			if !ok {
				continue
			}
			if a, b := col.declared.affinity(), now.declared.affinity(); a != b {
				add(change{column: col, from: string(a), kind: affinityChanged, table: name, to: string(b)})
			}
			if col.collation != now.collation {
				add(change{column: col, from: string(col.collation), kind: collationChanged, table: name, to: string(now.collation)})
			}
		}
		var added []string
		for _, col := range cur.columns {
			if _, ok := old.column(col.name); ok {
				continue
			}
			added = append(added, string(col.name))
			switch {
			case col.hidden != 0:
				add(change{column: col, kind: generatedColumnAdded, table: name})
			case col.notNull && !col.hasDefault():
				add(change{column: col, kind: notNullColumnAdded, table: name})
			default:
				add(change{column: col, kind: columnAdded, table: name})
			}
		}
		for _, i := range slices.Sorted(maps.Keys(old.indexes)) {
			now, ok := cur.indexes[i]
			if !ok || now.shape != old.indexes[i].shape {
				add(change{kind: indexChanged, object: i, table: name})
			}
			if was := old.indexes[i].collations; ok && !slices.Equal(was, now.collations) {
				add(change{from: fmt.Sprint(was), kind: indexCollationChanged, object: i, table: name, to: fmt.Sprint(now.collations)})
			}
		}
		for _, i := range slices.Sorted(maps.Keys(cur.indexes)) {
			if _, ok := old.indexes[i]; ok {
				continue
			}
			switch index := cur.indexes[i]; {
			case index.expressed:
				add(change{kind: expressionIndexAdded, object: i, table: name})
			case index.unique || index.partial:
				add(change{kind: uniqueIndexAdded, object: i, table: name})
			default:
				add(change{kind: indexAdded, object: i, table: name})
			}
		}
		remaining := map[string]int{}
		for _, k := range cur.foreignKeys {
			remaining[k.shape]++
		}
		for _, k := range old.foreignKeys {
			if remaining[k.shape]--; remaining[k.shape] < 0 {
				add(change{kind: foreignKeysChanged, table: name})
				break
			}
		}
		inserted, ok := onlyAddsColumns(old.sql, cur.sql, added)
		if !ok {
			add(change{kind: statementChanged, table: name})
		}
		existing := map[string]column{}
		for _, col := range old.columns {
			existing[strings.ToLower(string(col.name))] = col
		}
		for _, n := range checked(inserted) {
			if col, ok := existing[n]; ok {
				add(change{column: col, kind: checksExistingColumn, table: name})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(after.tables)) {
		cur := after.tables[name]
		if _, ok := before.tables[name]; ok {
			continue
		}
		add(change{kind: tableAdded, table: name})
		if cur.withoutRowid {
			add(change{kind: rowidlessTableAdded, table: name})
		}
		if cur.strict {
			add(change{kind: strictTableAdded, table: name})
		}
		for _, col := range cur.columns {
			if col.hidden != 0 {
				add(change{column: col, kind: generatedColumnAdded, table: name})
			}
		}
		for _, i := range slices.Sorted(maps.Keys(cur.indexes)) {
			switch index := cur.indexes[i]; {
			case index.expressed:
				add(change{kind: expressionIndexAdded, object: i, table: name})
			case index.created:
				add(change{kind: indexAdded, object: i, table: name})
			}
		}
	}
	for _, object := range slices.Sorted(maps.Keys(after.objects)) {
		kind, name, _ := strings.Cut(object, " ")
		old, existed := before.objects[object]
		switch {
		case !existed && kind == "trigger":
			add(change{kind: triggerAdded, object: objectName(name)})
		case !existed && kind == "view":
			add(change{kind: viewAdded, object: objectName(name)})
		case existed && kind != "table" && old != after.objects[object]:
			add(change{detail: kind, kind: objectChanged, object: objectName(name)})
		}
	}
	for _, object := range slices.Sorted(maps.Keys(before.objects)) {
		kind, name, _ := strings.Cut(object, " ")
		if _, ok := after.objects[object]; !ok && kind != "table" {
			add(change{detail: kind, kind: objectMissing, object: objectName(name)})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(after.tables)) {
		known := map[string]int{}
		for _, k := range before.tables[name].foreignKeys {
			known[k.shape]++
		}
		for _, k := range after.tables[name].foreignKeys {
			if known[k.shape] > 0 {
				known[k.shape]--
				continue
			}
			if _, existing := before.tables[k.parent]; existing && k.onDelete != "CASCADE" && k.onDelete != "SET NULL" {
				add(change{kind: restrictiveForeignKey, table: name, to: string(k.parent)})
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(before.pragmas)) {
		if after.pragmas[name] != before.pragmas[name] {
			add(change{kind: pragmaChanged, object: objectName(name)})
		}
	}
	return changes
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
