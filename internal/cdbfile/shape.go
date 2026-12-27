package cdbfile

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/cockroachdb/errors"
)

type Column struct {
	Name     string
	Primary  int
	Required int
	Type     string
}

type Table struct {
	Columns     []Column
	Defaults    map[string]string `json:"-"`
	ForeignKeys string
	Indexes     map[string]string
}

type Shape map[string]Table

const shapeTables = "WITH t AS MATERIALIZED (SELECT name FROM main.sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version') "

func ReadShape(ctx context.Context, db Queryer) (Shape, error) {
	s := Shape{}
	err := queryEach(ctx, db, shapeTables+`SELECT t.name,c.name,c.type,c."notnull",c.pk,c.dflt_value FROM t JOIN pragma_table_info(t.name,'main') c ORDER BY t.name,c.name`, func(rows *sql.Rows) error {
		var name string
		var c Column
		var value sql.NullString
		if err := rows.Scan(&name, &c.Name, &c.Type, &c.Required, &c.Primary, &value); err != nil {
			return err
		}
		t, ok := s[name]
		if !ok {
			t.Defaults = map[string]string{}
			t.Indexes = map[string]string{}
		}
		t.Columns = append(t.Columns, c)
		if value.Valid {
			t.Defaults[c.Name] = value.String
		}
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
SELECT t.name,i.name,i."unique",i.origin,i.partial,coalesce(x.sql,''),(SELECT coalesce(group_concat(coalesce(name,''),','),'') FROM pragma_index_info(i.name,'main')) FROM t JOIN pragma_index_list(t.name,'main') i JOIN x ON x.name=i.name`, func(rows *sql.Rows) error {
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

// ! Match requires every table of expected to have exactly its columns and foreign keys, and its indexes.
func Match(expected, actual Shape) error {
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

// ! Contain requires actual to have everything in expected. It may have more, as a file of a newer minor
// ! version does, unless a writer that doesn't know a new column couldn't insert a row.
func Contain(expected, actual Shape) error {
	for name, want := range expected {
		got, ok := actual[name]
		if !ok {
			return errors.Errorf("unsupported cdb schema: no table %s", name)
		}
		columns := map[string]Column{}
		for _, c := range got.Columns {
			columns[c.Name] = c
		}
		for _, c := range want.Columns {
			if have, ok := columns[c.Name]; !ok || have != c {
				return errors.Errorf("unsupported cdb schema shape for %s.%s", name, c.Name)
			}
			delete(columns, c.Name)
		}
		for _, c := range columns {
			_, defaulted := got.Defaults[c.Name]
			if c.Primary != 0 || c.Required != 0 && !defaulted {
				return errors.Errorf("unsupported cdb column %s.%s", name, c.Name)
			}
		}
		if err := containForeignKeys(name, want.ForeignKeys, got.ForeignKeys); err != nil {
			return err
		}
		for index, required := range want.Indexes {
			if got.Indexes[index] != required {
				return errors.Errorf("unsupported cdb index %s", index)
			}
		}
	}
	return nil
}

// ! containForeignKeys compares references without their ids, which SQLite numbers from the last one
// ! declared, so a column added later shifts them.
func containForeignKeys(table, expected, actual string) error {
	want, err := references(expected)
	if err != nil {
		return errors.Wrapf(err, "cdb: foreign keys of %s", table)
	}
	have, err := references(actual)
	if err != nil {
		return errors.Wrapf(err, "cdb: foreign keys of %s", table)
	}
	for reference, n := range want {
		if have[reference] < n {
			return errors.Errorf("unsupported cdb foreign keys for %s", table)
		}
	}
	return nil
}

func references(list string) (map[string]int, error) {
	var rows [][]any
	if err := json.Unmarshal([]byte(list), &rows); err != nil {
		return nil, err
	}
	byID := map[string]string{}
	for _, row := range rows {
		byID[fmt.Sprint(row[0])] += fmt.Sprintf("%q", row[1:])
	}
	out := map[string]int{}
	for _, reference := range byID {
		out[reference]++
	}
	return out, nil
}

func queryEach(ctx context.Context, db Queryer, query string, f func(rows *sql.Rows) error) error {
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
