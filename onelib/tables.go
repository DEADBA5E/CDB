package onelib

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/cockroachdb/errors"
	_ "modernc.org/sqlite"
)

type Row map[string]any

type Table struct {
	Columns []string
	Rows    []Row
}

type Tables struct {
	Schema []string
	Tables map[string]*Table
}

func openPlain(path string) (*sql.DB, error) {
	u := url.URL{Path: path, RawQuery: "_pragma=journal_mode(DELETE)", Scheme: "file"}
	conn, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errors.Wrap(err, "onelib: open")
	}
	conn.SetMaxOpenConns(1)
	return conn, nil
}

func ReadFile(ctx context.Context, path string) (Tables, error) {
	enc, err := os.ReadFile(path)
	if err != nil {
		return Tables{}, errors.Wrap(err, "onelib: read")
	}
	return Read(ctx, enc)
}

// ! Read is ReadFile for a database that is in memory, such as one from a player's drive.
func Read(ctx context.Context, enc []byte) (Tables, error) {
	plain, err := Decrypt(enc)
	if err != nil {
		return Tables{}, err
	}
	dir, err := os.MkdirTemp("", "onelib-*")
	if err != nil {
		return Tables{}, errors.Wrap(err, "onelib: read")
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(tmp, plain, 0o600); err != nil {
		return Tables{}, errors.Wrap(err, "onelib: read")
	}
	conn, err := openPlain(tmp)
	if err != nil {
		return Tables{}, err
	}
	defer conn.Close()
	return readTables(ctx, conn)
}

func readTables(ctx context.Context, conn *sql.DB) (Tables, error) {
	t := Tables{Tables: map[string]*Table{}}
	rows, err := conn.QueryContext(ctx, "SELECT type, name, sql FROM sqlite_schema WHERE sql IS NOT NULL ORDER BY rowid")
	if err != nil {
		return t, errors.Wrap(err, "onelib: schema")
	}
	var names []string
	for rows.Next() {
		var typ, name, stmt string
		if err := rows.Scan(&typ, &name, &stmt); err != nil {
			rows.Close()
			return t, errors.Wrap(err, "onelib: schema")
		}
		t.Schema = append(t.Schema, stmt)
		if typ == "table" {
			names = append(names, name)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return t, errors.Wrap(err, "onelib: schema")
	}
	for _, name := range names {
		table, err := readTable(ctx, conn, name)
		if err != nil {
			return t, err
		}
		t.Tables[name] = table
	}
	return t, nil
}

func readTable(ctx context.Context, conn *sql.DB, name string) (*Table, error) {
	rows, err := conn.QueryContext(ctx, fmt.Sprintf("SELECT * FROM %q ORDER BY rowid", name))
	if err != nil {
		return nil, errors.Wrapf(err, "onelib: read %s", name)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, errors.Wrapf(err, "onelib: read %s", name)
	}
	t := &Table{Columns: cols}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, errors.Wrapf(err, "onelib: read %s", name)
		}
		row := Row{}
		for i, c := range cols {
			row[c] = vals[i]
		}
		t.Rows = append(t.Rows, row)
	}
	return t, errors.Wrapf(rows.Err(), "onelib: read %s", name)
}

func WriteFile(ctx context.Context, path string, t Tables) error {
	dir, err := os.MkdirTemp("", "onelib-*")
	if err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(tmp, emptyDatabase(), 0o600); err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	if err := writeTables(ctx, tmp, t); err != nil {
		return err
	}
	plain, err := os.ReadFile(tmp)
	if err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	enc, err := Encrypt(plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	return errors.Wrap(os.WriteFile(path, enc, 0o644), "onelib: write")
}

func writeTables(ctx context.Context, path string, t Tables) error {
	conn, err := openPlain(path)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	defer tx.Rollback()
	for _, stmt := range t.Schema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return errors.Wrapf(err, "onelib: schema %q", stmt)
		}
	}
	for name, table := range t.Tables {
		cols, err := columns(ctx, tx, name)
		if err != nil {
			return err
		}
		if err := insertRows(ctx, tx, name, cols, table.Rows); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.Wrap(err, "onelib: write")
	}
	return errors.Wrap(conn.Close(), "onelib: write")
}

func columns(ctx context.Context, tx *sql.Tx, name string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", name)
	if err != nil {
		return nil, errors.Wrapf(err, "onelib: columns %s", name)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, errors.Wrapf(err, "onelib: columns %s", name)
		}
		cols = append(cols, c)
	}
	if len(cols) == 0 {
		return nil, errors.Newf("onelib: no table %s in schema", name)
	}
	return cols, errors.Wrapf(rows.Err(), "onelib: columns %s", name)
}

func insertRows(ctx context.Context, tx *sql.Tx, name string, cols []string, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = fmt.Sprintf("%q", c)
	}
	stmt, err := tx.PrepareContext(ctx, fmt.Sprintf("INSERT INTO %q (%s) VALUES (%s)", name, strings.Join(quoted, ", "), strings.TrimSuffix(strings.Repeat("?, ", len(quoted)), ", ")))
	if err != nil {
		return errors.Wrapf(err, "onelib: insert %s", name)
	}
	defer stmt.Close()
	args := make([]any, len(cols))
	for _, row := range rows {
		for i, c := range cols {
			args[i] = row[c]
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return errors.Wrapf(err, "onelib: insert %s", name)
		}
	}
	return nil
}
