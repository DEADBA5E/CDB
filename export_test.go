package cdb

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
	"testing/fstest"
)

func ReadShape(ctx context.Context, db DBTX) (any, error) {
	return readShape(ctx, db)
}

// ! MigrateWith applies the known migrations and then extra, numbered after them, to db.
func MigrateWith(ctx context.Context, db *sql.DB, extra ...string) error {
	known, err := knownMigrations()
	if err != nil {
		return err
	}
	all := append([]migration{}, known...)
	for _, up := range extra {
		all = append(all, migration{up: up, version: all[len(all)-1].version + 1})
	}
	_, err = applyMigrations(ctx, db, all)
	return err
}

func Head() (int64, error) {
	return head()
}

// ! UseMigrations adds files to the known migrations until the test ends.
func UseMigrations(t testing.TB, files map[string]string) {
	saved := migrationFiles()
	m := fstest.MapFS{}
	entries, err := fs.ReadDir(saved, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := fs.ReadFile(saved, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		m[e.Name()] = &fstest.MapFile{Data: data}
	}
	for name, data := range files {
		m[name] = &fstest.MapFile{Data: []byte(data)}
	}
	setMigrations(m)
	t.Cleanup(func() { setMigrations(saved) })
}

func setMigrations(files fs.FS) {
	migrationMu.Lock()
	migrationSource = files
	migrationMu.Unlock()
	shapesMu.Lock()
	shapes = map[int64]shape{}
	shapesMu.Unlock()
}
