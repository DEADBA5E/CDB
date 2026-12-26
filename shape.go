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
	ForeignKeys string
	Indexes     map[string]string
}

type shape map[string]table

var baseShape = sync.OnceValues(func() (shape, error) {
	db, err := openMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := up(context.Background(), db); err != nil {
		return nil, err
	}
	return readShape(context.Background(), db)
})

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
	err := queryEach(ctx, db, shapeTables+`SELECT t.name,c.name,c.type,c."notnull",c.pk FROM t JOIN pragma_table_info(t.name,'main') c ORDER BY t.name,c.name`, func(rows *sql.Rows) error {
		var name string
		var c column
		if err := rows.Scan(&name, &c.Name, &c.Type, &c.Required, &c.Primary); err != nil {
			return err
		}
		t, ok := s[name]
		if !ok {
			t.Indexes = map[string]string{}
		}
		t.Columns = append(t.Columns, c)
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
		s[name].Indexes[index] = fmt.Sprintf("%d:%s:%d:%s:%s", unique, origin, partial, strings.Join(strings.Fields(statement), " "), columns)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func validateShape(ctx context.Context, db DBTX) error {
	version, err := userVersion(ctx, db)
	if err != nil {
		return err
	}
	expect := baseShape
	if version == v1Version {
		expect = v1Shape
	}
	expected, err := expect()
	if err != nil {
		return err
	}
	actual, err := readShape(ctx, db)
	if err != nil {
		return err
	}
	for name, want := range expected {
		got := actual[name]
		if !reflect.DeepEqual(got.Columns, want.Columns) {
			return errors.Errorf("unsupported cdb schema shape for %s", name)
		}
		if got.ForeignKeys != want.ForeignKeys {
			return errors.Errorf("unsupported cdb foreign keys for %s", name)
		}
		for index, required := range want.Indexes {
			actual, ok := got.Indexes[index]
			if !ok && version != v1Version && optionalIndexes[index] {
				continue
			}
			if actual != required {
				return errors.Errorf("unsupported cdb index %s", index)
			}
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
