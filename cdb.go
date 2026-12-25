package cdb

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/cockroachdb/errors"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

const Version int64 = 1

//go:embed migrations/*.sql
var migrations embed.FS

var memoryID atomic.Uint64

func Open(ctx context.Context, path string) (*sql.DB, error) {
	db, err := openFile(path, "rwc")
	if err != nil {
		return nil, err
	}
	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, errors.Wrapf(err, "%s", path)
	}
	return db, nil
}

func OpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	db, err := openFile(path, "ro")
	if err != nil {
		return nil, err
	}
	if err := Validate(ctx, db); err != nil {
		_ = db.Close()
		return nil, errors.Wrapf(err, "%s", path)
	}
	return db, nil
}

// ! OpenQuick opens a library read-only and checks its version and schema but not its data, for
// ! readers that open a file often. OpenReadOnly validates all of it.
func OpenQuick(ctx context.Context, path string) (*sql.DB, error) {
	return openQuick(ctx, path, "ro")
}

func openQuick(ctx context.Context, path, mode string) (*sql.DB, error) {
	db, err := openFile(path, mode)
	if err != nil {
		return nil, err
	}
	if err := errors.CombineErrors(CheckVersion(ctx, db), validateShape(ctx, db)); err != nil {
		_ = db.Close()
		return nil, errors.Wrapf(err, "%s", path)
	}
	return db, nil
}

// ! OpenQuickWrite is OpenQuick for changing a library that already exists. Its transactions take the
// ! write lock when they begin, so what they read can't change before they write.
func OpenQuickWrite(ctx context.Context, path string) (*sql.DB, error) {
	return openQuick(ctx, path, "rw")
}

func OpenMemory(ctx context.Context) (*sql.DB, error) {
	db, err := openMemory()
	if err != nil {
		return nil, err
	}
	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func Migrate(ctx context.Context, db *sql.DB) error {
	var tables, version int64
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables); err != nil {
		return err
	}
	if tables != 0 || version != 0 {
		return Validate(ctx, db)
	}
	return up(ctx, db)
}

func up(ctx context.Context, db *sql.DB) error {
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, dir, goose.WithLogger(goose.NopLogger()))
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}

func CheckVersion(ctx context.Context, db DBTX) error {
	var version int64
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != Version {
		return errors.Errorf("unsupported cdb schema %d (supported %d)", version, Version)
	}
	var migration int64
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(version_id),0) FROM goose_db_version WHERE is_applied").Scan(&migration); err != nil {
		return err
	}
	if migration != Version {
		return errors.Errorf("cdb schema/migration mismatch: %d/%d", version, migration)
	}
	return nil
}

func Validate(ctx context.Context, db DBTX) error {
	if err := CheckVersion(ctx, db); err != nil {
		return err
	}
	if err := validateShape(ctx, db); err != nil {
		return err
	}
	if err := validateIntegrity(ctx, db); err != nil {
		return err
	}
	return validateInvariants(ctx, db)
}

func openMemory() (*sql.DB, error) {
	q := pragmas()
	q.Set("cache", "shared")
	q.Set("mode", "memory")
	return sql.Open("sqlite", fmt.Sprintf("file:cdb-memory-%d?%s", memoryID.Add(1), q.Encode()))
}

func openFile(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := fileURL(absolute)
	q := pragmas()
	q.Set("mode", mode)
	if mode == "rw" {
		q.Set("_txlock", "immediate")
	}
	u.RawQuery = q.Encode()
	return sql.Open("sqlite", u.String())
}

func fileURL(path string) *url.URL {
	normalized := filepath.ToSlash(path)
	switch {
	case windowsDrive(path):
		normalized = "/" + strings.ReplaceAll(path, `\`, "/")
	case strings.HasPrefix(path, `\\`):
		normalized = strings.ReplaceAll(path, `\`, "/")
	}
	return &url.URL{Path: normalized, Scheme: "file"}
}

func windowsDrive(path string) bool {
	if len(path) < 3 || path[1] != ':' || (path[2] != '/' && path[2] != '\\') {
		return false
	}
	return ('a' <= path[0] && path[0] <= 'z') || ('A' <= path[0] && path[0] <= 'Z')
}

func pragmas() url.Values {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	return q
}

func validateIntegrity(ctx context.Context, db DBTX) error {
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.Errorf("cdb integrity check: %s", result)
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("cdb contains invalid foreign key references")
	}
	return rows.Err()
}

func sqlIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
