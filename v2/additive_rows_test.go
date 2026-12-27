package v2

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/cockroachdb/errors"
)

type sqlValue interface {
	arg() any
	key() string
}

type (
	sqlNull    struct{}
	sqlInteger int64
	sqlReal    float64
	sqlText    string
	sqlBlob    []byte
)

func (sqlNull) arg() any    { return nil }
func (sqlNull) key() string { return "null" }

func (v sqlInteger) arg() any    { return int64(v) }
func (v sqlInteger) key() string { return "integer " + strconv.FormatInt(int64(v), 10) }

func (v sqlReal) arg() any    { return float64(v) }
func (v sqlReal) key() string { return "real " + strconv.FormatFloat(float64(v), 'g', -1, 64) }

func (v sqlText) arg() any    { return string(v) }
func (v sqlText) key() string { return "text " + strconv.Quote(string(v)) }

func (v sqlBlob) arg() any    { return []byte(v) }
func (v sqlBlob) key() string { return "blob x'" + hex.EncodeToString(v) + "'" }

func short(v sqlValue) string {
	k := v.key()
	if len(k) > 32 {
		return fmt.Sprintf("%s... (%d bytes)", k[:24], len(k))
	}
	return k
}

func fromDriver(v any) (sqlValue, error) {
	switch v := v.(type) {
	case nil:
		return sqlNull{}, nil
	case int64:
		return sqlInteger(v), nil
	case float64:
		return sqlReal(v), nil
	case string:
		return sqlText(v), nil
	case []byte:
		return sqlBlob(slices.Clone(v)), nil
	}
	return nil, errors.Newf("unexpected %T from SQLite", v)
}

func seeded(n int, alphabet string) string {
	rng := rand.New(rand.NewPCG(2, 27))
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[rng.IntN(len(alphabet))]
	}
	return string(b)
}

var (
	blobs    = []sqlValue{sqlBlob{}, sqlBlob{0}, sqlBlob(seeded(16384, "\x00\x01\x7f\x80\xfe\xff"))}
	integers = []sqlValue{sqlInteger(0), sqlInteger(-1), sqlInteger(1), sqlInteger(math.MaxInt64), sqlInteger(math.MinInt64)}
	reals    = []sqlValue{sqlReal(0), sqlReal(math.Copysign(0, -1)), sqlReal(math.NaN()), sqlReal(math.Inf(1)), sqlReal(math.Inf(-1)), sqlReal(math.SmallestNonzeroFloat64), sqlReal(math.MaxFloat64), sqlReal(1e15 + 0.5)}
	texts    = []sqlValue{sqlText(""), sqlText(seeded(8192, "abcdefghijklmnopqrstuvwxyz ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")), sqlText("Ünïcödé ☃ 日本語 🎧 e\u0301"), sqlText("007")}
)

// ! generators gives each affinity the values SQLite keeps in the storage classes it prefers.
var generators = map[affinity][]sqlValue{
	blobAffinity:    slices.Concat(integers, reals, texts, blobs),
	integerAffinity: integers,
	numericAffinity: slices.Concat(integers, reals, texts),
	realAffinity:    reals,
	textAffinity:    texts,
}

// ! otherClasses holds one value of each storage class, which a column of any affinity can hold too.
var otherClasses = []sqlValue{sqlInteger(7), sqlReal(2.5), sqlText("7"), sqlBlob{7}}

type parentRow struct {
	table  tableName
	values []sqlValue
}

type plannedRow struct {
	about  string
	values []sqlValue
	want   []sqlValue
}

type tablePlan struct {
	parents []parentRow
	rows    []plannedRow
	table   tableName
}

func names(columns []column) []columnName {
	out := make([]columnName, len(columns))
	for i, c := range columns {
		out[i] = c.name
	}
	return out
}

func insertRow(ctx context.Context, conn *sql.Conn, table tableName, columns []columnName, values []sqlValue) error {
	quoted := make([]string, len(columns))
	args := make([]any, len(values))
	for i, c := range columns {
		quoted[i], args[i] = cdbfile.Ident(string(c)), values[i].arg()
	}
	_, err := conn.ExecContext(ctx, "INSERT INTO "+cdbfile.Ident(string(table))+" ("+strings.Join(quoted, ", ")+") VALUES ("+strings.TrimSuffix(strings.Repeat("?, ", len(args)), ", ")+")", args...)
	return err
}

func selectRow(ctx context.Context, conn *sql.Conn, table tableName, columns []columnName, where string, args ...any) ([]sqlValue, bool, error) {
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = "+" + cdbfile.Ident(string(c))
	}
	raw := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range raw {
		pointers[i] = &raw[i]
	}
	err := conn.QueryRowContext(ctx, "SELECT "+strings.Join(quoted, ", ")+" FROM "+cdbfile.Ident(string(table))+" "+where, args...).Scan(pointers...)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	out := make([]sqlValue, len(raw))
	for i, v := range raw {
		if out[i], err = fromDriver(v); err != nil {
			return nil, false, err
		}
	}
	return out, true, nil
}

// ! tryRow inserts a row and reads back the columns in read, then rolls the insert back.
func tryRow(ctx context.Context, conn *sql.Conn, table tableName, columns []columnName, values []sqlValue, read []columnName) ([]sqlValue, error) {
	if _, err := conn.ExecContext(ctx, "SAVEPOINT row_try"); err != nil {
		return nil, err
	}
	err := insertRow(ctx, conn, table, columns, values)
	var got []sqlValue
	if err == nil {
		got, _, err = selectRow(ctx, conn, table, read, "WHERE rowid = last_insert_rowid()")
	}
	if _, rollback := conn.ExecContext(ctx, "ROLLBACK TO row_try; RELEASE row_try"); rollback != nil {
		return nil, rollback
	}
	return got, err
}

type rowBuilder struct {
	c       catalog
	conn    *sql.Conn
	ctx     context.Context
	fresh   int64
	parents []parentRow
}

func (b *rowBuilder) next(a affinity) sqlValue {
	b.fresh++
	if a == textAffinity || a == blobAffinity {
		return sqlText(fmt.Sprintf("typed-%d", b.fresh))
	}
	return sqlInteger(1<<40 + b.fresh)
}

// ! baseRow builds a row of name that SQLite accepts, from its first row in the fixture or, without one,
// ! from defaults. It gives every unique key a fresh value, and a key made only of foreign key columns a
// ! fresh parent, which it inserts.
func (b *rowBuilder) baseRow(name tableName, depth int) ([]sqlValue, error) {
	if depth > 8 {
		return nil, errors.Newf("foreign keys from %s nest too deep", name)
	}
	t := b.c.tables[name]
	columns := t.writable()
	at := map[columnName]int{}
	for i, c := range columns {
		at[c.name] = i
	}
	values, found, err := selectRow(b.ctx, b.conn, name, names(columns), "ORDER BY rowid LIMIT 1")
	if err != nil {
		return nil, err
	}
	if !found {
		values = make([]sqlValue, len(columns))
		for i, c := range columns {
			switch {
			case !c.notNull:
				values[i] = sqlNull{}
			case c.hasDefault():
				var v any
				if err := b.conn.QueryRowContext(b.ctx, "SELECT "+c.defaultSQL).Scan(&v); err != nil {
					return nil, err
				}
				if values[i], err = fromDriver(v); err != nil {
					return nil, err
				}
			default:
				values[i] = generators[c.declared.affinity()][0]
			}
		}
		for _, k := range t.foreignKeys {
			if slices.ContainsFunc(k.from, func(n columnName) bool { return !columns[at[n]].notNull }) {
				for _, n := range k.from {
					values[at[n]] = sqlNull{}
				}
				continue
			}
			if err := b.link(values, at, k, depth); err != nil {
				return nil, err
			}
		}
	}
	inForeignKey := map[columnName]bool{}
	for _, k := range t.foreignKeys {
		for _, n := range k.from {
			inForeignKey[n] = true
		}
	}
	for _, key := range t.uniqueKeys() {
		if i := slices.IndexFunc(key, func(n columnName) bool { return !inForeignKey[n] }); i >= 0 {
			values[at[key[i]]] = b.next(columns[at[key[i]]].declared.affinity())
			continue
		}
		i := slices.IndexFunc(t.foreignKeys, func(k foreignKey) bool { return slices.Contains(k.from, key[0]) })
		if err := b.link(values, at, t.foreignKeys[i], depth); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// ! link inserts a fresh parent row for k and points the row's foreign key columns at it.
func (b *rowBuilder) link(values []sqlValue, at map[columnName]int, k foreignKey, depth int) error {
	parent := b.c.tables[k.parent]
	row, err := b.baseRow(k.parent, depth+1)
	if err != nil {
		return err
	}
	columns := names(parent.writable())
	if err := insertRow(b.ctx, b.conn, k.parent, columns, row); err != nil {
		return errors.Wrapf(err, "parent row in %s", k.parent)
	}
	b.parents = append(b.parents, parentRow{table: k.parent, values: row})
	to := k.to
	if len(to) == 0 {
		to = parent.uniqueKeys()[0]
	}
	for j, from := range k.from {
		values[at[from]] = row[slices.Index(columns, to[j])]
	}
	return nil
}

func candidates(c column, fixture []sqlValue) []sqlValue {
	var out []sqlValue
	if !c.notNull {
		out = append(out, sqlNull{})
	}
	return slices.Concat(out, generators[c.declared.affinity()], otherClasses, fixture)
}

func describe(columns []column, base, row []sqlValue) string {
	var diffs []string
	for i, c := range columns {
		if row[i].key() != base[i].key() {
			diffs = append(diffs, string(c.name)+"="+short(row[i]))
		}
	}
	if len(diffs) == 0 {
		return "(a row like the fixture's)"
	}
	if len(diffs) > 3 {
		diffs = append(diffs[:3], fmt.Sprintf("and %d more", len(diffs)-3))
	}
	return "(" + strings.Join(diffs, ", ") + ")"
}

// ! planTable finds rows of name that SQLite accepts at the version of c: one from the fixture, then, for
// ! each column, every generated value that is accepted on its own. It combines the accepted values into a
// ! few rows, a seeded offset per column, and keeps a row of one changed value where a combination fails.
func planTable(ctx context.Context, conn *sql.Conn, c catalog, name tableName) (tablePlan, error) {
	plan := tablePlan{table: name}
	if _, err := conn.ExecContext(ctx, "SAVEPOINT row_plan"); err != nil {
		return plan, err
	}
	defer conn.ExecContext(ctx, "ROLLBACK TO row_plan; RELEASE row_plan")
	b := &rowBuilder{c: c, conn: conn, ctx: ctx}
	base, err := b.baseRow(name, 0)
	if err != nil {
		return plan, errors.Wrapf(err, "building a row of %s", name)
	}
	plan.parents = b.parents
	columns := c.tables[name].writable()
	read := names(columns)
	want, err := tryRow(ctx, conn, name, read, base, read)
	if err != nil {
		return plan, errors.Wrapf(err, "no row of %s can be written; add one to testdata/baseline/data.sql", name)
	}
	plan.rows = append(plan.rows, plannedRow{about: describe(columns, base, base), values: base, want: want})
	accepted := make([][]sqlValue, len(columns))
	for i, col := range columns {
		fixture, err := queryValues(ctx, conn, "SELECT DISTINCT +"+cdbfile.Ident(string(col.name))+" FROM "+cdbfile.Ident(string(name))+" LIMIT 16")
		if err != nil {
			return plan, err
		}
		accepted[i] = []sqlValue{base[i]}
		seen := map[string]bool{base[i].key(): true}
		for _, v := range candidates(col, fixture) {
			if seen[v.key()] {
				continue
			}
			seen[v.key()] = true
			row := slices.Clone(base)
			row[i] = v
			if _, err := tryRow(ctx, conn, name, read, row, read); err == nil {
				accepted[i] = append(accepted[i], v)
			}
		}
	}
	h := fnv.New64a()
	h.Write([]byte(name))
	rng := rand.New(rand.NewPCG(27, h.Sum64()))
	offsets := make([]int, len(columns))
	rows := 0
	for i := range columns {
		offsets[i] = rng.IntN(len(accepted[i]))
		rows = max(rows, len(accepted[i]))
	}
	singles := map[[2]int]bool{}
	for r := range rows {
		row := make([]sqlValue, len(columns))
		for i := range columns {
			row[i] = accepted[i][(r+offsets[i])%len(accepted[i])]
		}
		if want, err := tryRow(ctx, conn, name, read, row, read); err == nil {
			plan.rows = append(plan.rows, plannedRow{about: describe(columns, base, row), values: row, want: want})
			continue
		}
		for i := range columns {
			j := (r + offsets[i]) % len(accepted[i])
			if j == 0 || singles[[2]int{i, j}] {
				continue
			}
			singles[[2]int{i, j}] = true
			single := slices.Clone(base)
			single[i] = accepted[i][j]
			want, err := tryRow(ctx, conn, name, read, single, read)
			if err != nil {
				return plan, errors.Wrapf(err, "%s accepted %s once and then refused it", name, describe(columns, base, single))
			}
			plan.rows = append(plan.rows, plannedRow{about: describe(columns, base, single), values: single, want: want})
		}
	}
	return plan, nil
}

func queryValues(ctx context.Context, conn *sql.Conn, query string) ([]sqlValue, error) {
	var out []sqlValue
	err := eachRow(ctx, conn, query, nil, func(rows *sql.Rows) error {
		var raw any
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		v, err := fromDriver(raw)
		out = append(out, v)
		return err
	})
	return out, err
}

var rowPlans = struct {
	sync.Mutex
	plans map[string][]tablePlan
}{plans: map[string][]tablePlan{}}

// ! planRows plans the rows of every table once for each list of migrations, since the rows depend only on
// ! the migrations and the fixture.
func planRows(ctx context.Context, conn *sql.Conn, c catalog, prior []migration) ([]tablePlan, error) {
	var key strings.Builder
	for _, m := range prior {
		key.WriteString(m.sql + "\x00")
	}
	rowPlans.Lock()
	defer rowPlans.Unlock()
	if plans, ok := rowPlans.plans[key.String()]; ok {
		return plans, nil
	}
	var plans []tablePlan
	for _, name := range slices.Sorted(maps.Keys(c.tables)) {
		plan, err := planTable(ctx, conn, c, name)
		if err != nil {
			return nil, err
		}
		plans = append(plans, plan)
	}
	rowPlans.plans[key.String()] = plans
	return plans, nil
}

func readBackDiff(columns []columnName, want, got []sqlValue) string {
	for i, c := range columns {
		if want[i].key() != got[i].key() {
			return fmt.Sprintf("%s was %s, is %s", c, short(want[i]), short(got[i]))
		}
	}
	return ""
}

// ! checkRows inserts the planned rows into the migrated database, each rolled back, as a program that
// ! knows only before writes them and as a newer one that writes its new columns as views show them in an
// ! older file: their defaults, or null. Each must succeed and read back the same through the older columns.
func checkRows(ctx context.Context, conn *sql.Conn, before, after catalog, plans []tablePlan) ([]change, error) {
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		return nil, err
	}
	var changes []change
	for _, plan := range plans {
		cur, ok := after.tables[plan.table]
		if !ok {
			continue
		}
		older := names(before.tables[plan.table].writable())
		newer := slices.Clone(older)
		var newValues []sqlValue
		for _, col := range cur.writable() {
			if _, ok := before.tables[plan.table].column(col.name); ok || col.hasDefault() {
				continue
			}
			newer = append(newer, col.name)
			newValues = append(newValues, sqlNull{})
		}
		found, err := checkTable(ctx, conn, before, plan, older, newer, newValues)
		if err != nil {
			return nil, err
		}
		changes = append(changes, found...)
	}
	return changes, nil
}

func checkTable(ctx context.Context, conn *sql.Conn, before catalog, plan tablePlan, older, newer []columnName, newValues []sqlValue) ([]change, error) {
	if _, err := conn.ExecContext(ctx, "SAVEPOINT row_check"); err != nil {
		return nil, err
	}
	defer conn.ExecContext(ctx, "ROLLBACK TO row_check; RELEASE row_check")
	for _, p := range plan.parents {
		if err := insertRow(ctx, conn, p.table, names(before.tables[p.table].writable()), p.values); err != nil {
			return []change{{detail: "(a parent row in " + string(p.table) + "): " + err.Error(), kind: olderWriteFails, table: plan.table}}, nil
		}
	}
	found := map[changeKind]bool{}
	var changes []change
	report := func(kind changeKind, detail string) {
		if !found[kind] {
			found[kind] = true
			changes = append(changes, change{detail: detail, kind: kind, table: plan.table})
		}
	}
	for _, row := range plan.rows {
		got, err := tryRow(ctx, conn, plan.table, older, row.values, older)
		if err != nil {
			report(olderWriteFails, row.about+": "+err.Error())
		} else if diff := readBackDiff(older, row.want, got); diff != "" {
			report(olderReadBackChanged, diff+" "+row.about)
		}
		if len(newer) == len(older) {
			continue
		}
		got, err = tryRow(ctx, conn, plan.table, newer, slices.Concat(row.values, newValues), older)
		if err != nil {
			report(newerWriteFails, row.about+": "+err.Error())
		} else if diff := readBackDiff(older, row.want, got); diff != "" {
			report(newerReadBackChanged, diff+" "+row.about)
		}
	}
	return changes, nil
}
