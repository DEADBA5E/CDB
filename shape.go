package cdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/cockroachdb/errors"
)

type column struct {
	Name     string
	Primary  int
	Required int
	Type     string
}

type table struct {
	Columns     []column
	Defaulted   map[string]bool `json:"-"`
	ForeignKeys string
	Indexes     map[string]string
}

type shape map[string]table

var (
	shapes   = map[int64]shape{}
	shapesMu sync.Mutex
)

// ! shapeAt is the shape of a version 2 file after the migrations up to level, made by applying them to an
// ! empty database.
func shapeAt(ctx context.Context, level int64) (shape, error) {
	shapesMu.Lock()
	defer shapesMu.Unlock()
	if s, ok := shapes[level]; ok {
		return s, nil
	}
	db, err := openMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	p, err := provider(db)
	if err != nil {
		return nil, err
	}
	if _, err := p.UpTo(ctx, level); err != nil {
		return nil, err
	}
	s, err := readShape(ctx, db)
	if err == nil {
		shapes[level] = s
	}
	return s, err
}

// ! optionalIndexes only speed up queries. A version 2 file written before one was added opens
// ! without it, and gains it when opened to write.
var optionalIndexes = map[string]bool{"waveforms_kind": true}

var optionalIndexStatements = sync.OnceValues(func() ([]string, error) {
	db, err := openMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := up(context.Background(), db); err != nil {
		return nil, err
	}
	var out []string
	err = queryEach(context.Background(), db, "SELECT name, sql FROM sqlite_schema WHERE type='index' AND sql IS NOT NULL ORDER BY name", func(rows *sql.Rows) error {
		var name, statement string
		if err := rows.Scan(&name, &statement); err != nil {
			return err
		}
		if optionalIndexes[name] {
			out = append(out, strings.Replace(statement, "CREATE INDEX ", "CREATE INDEX IF NOT EXISTS ", 1))
		}
		return nil
	})
	return out, err
})

// ! addOptionalIndexes never fails an open: without an index a library is only slower. It doesn't wait
// ! for another writer, and leaves the index for a later open instead.
func addOptionalIndexes(ctx context.Context, db *sql.DB) {
	if version, err := userVersion(ctx, db); err != nil || version == v1Version {
		return
	}
	statements, err := optionalIndexStatements()
	if err != nil {
		return
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		return
	}
	defer conn.ExecContext(ctx, "PRAGMA busy_timeout=5000")
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return
		}
	}
}

var v1Shape = sync.OnceValues(func() (shape, error) {
	var s shape
	err := json.Unmarshal(v1ShapeJSON, &s)
	return s, errors.Wrap(err, "cdb: version 1 shape")
})

const shapeTables = "WITH t AS MATERIALIZED (SELECT name FROM main.sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version') "

func readShape(ctx context.Context, db DBTX) (shape, error) {
	s := shape{}
	err := queryEach(ctx, db, shapeTables+`SELECT t.name,c.name,c.type,c."notnull",c.pk,c.dflt_value IS NOT NULL FROM t JOIN pragma_table_info(t.name,'main') c ORDER BY t.name,c.name`, func(rows *sql.Rows) error {
		var name string
		var c column
		var defaulted bool
		if err := rows.Scan(&name, &c.Name, &c.Type, &c.Required, &c.Primary, &defaulted); err != nil {
			return err
		}
		t, ok := s[name]
		if !ok {
			t.Defaulted = map[string]bool{}
			t.Indexes = map[string]string{}
		}
		t.Columns = append(t.Columns, c)
		t.Defaulted[c.Name] = defaulted
		s[name] = t
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = queryEach(ctx, db, shapeTables+`SELECT name,(SELECT json_group_array(json_array(id,seq,"table","from","to",on_update,on_delete,match)) FROM pragma_foreign_key_list(t.name,'main')) FROM t`, func(rows *sql.Rows) error {
		var foreignKeys, name string
		if err := rows.Scan(&name, &foreignKeys); err != nil {
			return err
		}
		t := s[name]
		t.ForeignKeys = foreignKeys
		s[name] = t
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = queryEach(ctx, db, shapeTables+`,x AS MATERIALIZED (SELECT name,sql FROM main.sqlite_schema WHERE type='index')
SELECT t.name,i.name,i."unique",i.origin,i.partial,coalesce(x.sql,''),(SELECT group_concat(name,',') FROM pragma_index_info(i.name,'main')) FROM t JOIN pragma_index_list(t.name,'main') i JOIN x ON x.name=i.name`, func(rows *sql.Rows) error {
		var name, index, origin, statement, columns string
		var partial, unique int
		if err := rows.Scan(&name, &index, &unique, &origin, &partial, &statement, &columns); err != nil {
			return err
		}
		t := s[name]
		if t.Indexes == nil {
			t.Indexes = map[string]string{}
			s[name] = t
		}
		t.Indexes[index] = fmt.Sprintf("%d:%s:%d:%s:%s", unique, origin, partial, strings.Join(strings.Fields(statement), " "), columns)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ! validateShape requires exactly the tables, columns, foreign keys and indexes of version 1. A version 2
// ! file needs at least those of its migration level, or of the latest one this package knows, since
// ! migrations only add to a file. It reads the level before the shape, so a migration that lands in
// ! between leaves a newer shape against an older level, which still passes.
func validateShape(ctx context.Context, db DBTX) error {
	return snapshot(ctx, db, func(db DBTX) error {
		version, err := userVersion(ctx, db)
		if err != nil {
			return err
		}
		if version == v1Version {
			actual, err := readShape(ctx, db)
			if err != nil {
				return err
			}
			expected, err := v1Shape()
			if err != nil {
				return err
			}
			return matchShape(expected, actual)
		}
		level, err := Level(ctx, db)
		if err != nil {
			return err
		}
		actual, err := readShape(ctx, db)
		if err != nil {
			return err
		}
		latest, err := head()
		if err != nil {
			return err
		}
		expected, err := shapeAt(ctx, min(level, latest))
		if err != nil {
			return err
		}
		return containShape(expected, actual)
	})
}

// ! snapshot runs f inside one read transaction, so that its queries see the file in one state while
// ! another process migrates it.
func snapshot(ctx context.Context, db DBTX, f func(DBTX) error) error {
	pool, ok := db.(*sql.DB)
	if !ok {
		return f(db)
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	return f(conn)
}

func matchShape(expected, actual shape) error {
	for name, want := range expected {
		got := actual[name]
		if !reflect.DeepEqual(got.Columns, want.Columns) {
			return errors.Errorf("unsupported cdb schema shape for %s", name)
		}
		if got.ForeignKeys != want.ForeignKeys {
			return errors.Errorf("unsupported cdb foreign keys for %s", name)
		}
		for index, required := range want.Indexes {
			if got.Indexes[index] != required {
				return errors.Errorf("unsupported cdb index %s", index)
			}
		}
	}
	return nil
}

func containShape(expected, actual shape) error {
	for name, want := range expected {
		got, ok := actual[name]
		if !ok {
			return errors.Errorf("unsupported cdb schema: no table %s", name)
		}
		columns := map[string]column{}
		for _, c := range got.Columns {
			columns[c.Name] = c
		}
		for _, c := range want.Columns {
			have, ok := columns[c.Name]
			if !ok {
				return errors.Errorf("unsupported cdb schema shape for %s: no column %s", name, c.Name)
			}
			if have != c {
				return errors.Errorf("unsupported cdb schema shape for %s.%s", name, c.Name)
			}
			delete(columns, c.Name)
		}
		for _, c := range columns {
			if c.Primary != 0 || c.Required != 0 && !got.Defaulted[c.Name] {
				return errors.Errorf("unsupported cdb column %s.%s", name, c.Name)
			}
		}
		if err := containForeignKeys(name, want.ForeignKeys, got.ForeignKeys); err != nil {
			return err
		}
		for index, required := range want.Indexes {
			have, ok := got.Indexes[index]
			if !ok && optionalIndexes[index] {
				continue
			}
			if !ok {
				return errors.Errorf("unsupported cdb index %s", index)
			}
			if have != required {
				return errors.Errorf("unsupported cdb index %s", index)
			}
		}
	}
	return nil
}

// ! containForeignKeys compares references without their ids, which SQLite numbers from the last one
// ! declared, so a column added later shifts them.
func containForeignKeys(table, expected, actual string) error {
	references := func(list string) (map[string]int, error) {
		var rows [][]any
		if err := json.Unmarshal([]byte(list), &rows); err != nil {
			return nil, errors.Wrapf(err, "cdb: foreign keys of %s", table)
		}
		byID := map[string][]string{}
		var ids []string
		for _, row := range rows {
			id := fmt.Sprint(row[0])
			if _, ok := byID[id]; !ok {
				ids = append(ids, id)
			}
			byID[id] = append(byID[id], fmt.Sprint(row[1:]...))
		}
		out := map[string]int{}
		for _, id := range ids {
			out[strings.Join(byID[id], "|")]++
		}
		return out, nil
	}
	want, err := references(expected)
	if err != nil {
		return err
	}
	have, err := references(actual)
	if err != nil {
		return err
	}
	for reference, n := range want {
		if have[reference] < n {
			return errors.Errorf("unsupported cdb foreign keys for %s", table)
		}
	}
	return nil
}

func queryEach(ctx context.Context, db DBTX, query string, f func(rows *sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
