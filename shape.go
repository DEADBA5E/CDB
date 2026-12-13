package cdb

import (
	"context"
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

func readShape(ctx context.Context, db DBTX) (shape, error) {
	names, err := queryStrings(ctx, db, "SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version'")
	if err != nil {
		return nil, err
	}
	s := shape{}
	for _, name := range names {
		t := table{Indexes: map[string]string{}}
		rows, err := db.QueryContext(ctx, `SELECT name,type,"notnull",pk FROM pragma_table_info(?) ORDER BY name`, name)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c column
			if err := rows.Scan(&c.Name, &c.Type, &c.Required, &c.Primary); err != nil {
				rows.Close()
				return nil, err
			}
			t.Columns = append(t.Columns, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if err := db.QueryRowContext(ctx, `SELECT json_group_array(json_array(id,seq,"table","from","to",on_update,on_delete,match)) FROM pragma_foreign_key_list(?)`, name).Scan(&t.ForeignKeys); err != nil {
			return nil, err
		}
		rows, err = db.QueryContext(ctx, `SELECT i.name,i."unique",i.origin,i.partial,coalesce(s.sql,''),(SELECT group_concat(name,',') FROM pragma_index_info(i.name)) FROM pragma_index_list(?) i JOIN sqlite_schema s ON s.name=i.name ORDER BY i.name`, name)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var index, origin, sql, columns string
			var partial, unique int
			if err := rows.Scan(&index, &unique, &origin, &partial, &sql, &columns); err != nil {
				rows.Close()
				return nil, err
			}
			t.Indexes[index] = fmt.Sprintf("%d:%s:%d:%s:%s", unique, origin, partial, strings.Join(strings.Fields(sql), " "), columns)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		s[name] = t
	}
	return s, nil
}

func validateShape(ctx context.Context, db DBTX) error {
	expected, err := baseShape()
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
			if got.Indexes[index] != required {
				return errors.Errorf("unsupported cdb index %s", index)
			}
		}
	}
	return nil
}

func queryStrings(ctx context.Context, db DBTX, query string) ([]string, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
