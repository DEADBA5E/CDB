package cdb

import (
	"context"
	"database/sql"
	"embed"
	"encoding/binary"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/cockroachdb/errors"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

const Version int64 = 2

//go:embed migrations/*.sql
var migrations embed.FS

var memoryID atomic.Uint64

// ! Open opens a library, making it if there is none. One of version 1 opens read-only, with the names
// ! and columns of the current version.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "rwc", func(ctx context.Context, db *sql.DB) error {
		if err := Migrate(ctx, db); err != nil {
			return err
		}
		addOptionalIndexes(ctx, db)
		return nil
	})
}

func OpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "ro", func(ctx context.Context, db *sql.DB) error { return Validate(ctx, db) })
}

// ! OpenQuick opens a library read-only and checks its version and schema but not its data, for
// ! readers that open a file often. OpenReadOnly validates all of it.
func OpenQuick(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "ro", validateQuick)
}

func open(ctx context.Context, path, mode string, check func(context.Context, *sql.DB) error) (*sql.DB, error) {
	db, err := connect(ctx, path, mode)
	if err != nil {
		return nil, errors.Wrapf(err, "%s", path)
	}
	if err := check(ctx, db); err != nil {
		_ = db.Close()
		return nil, errors.Wrapf(err, "%s", path)
	}
	return db, nil
}

// ! connect reads the version through a read-only connection first, since closing a writable one can
// ! merge a leftover write-ahead log into a version 1 file. Only a file that is missing, or that an
// ! interrupted write left to repair and isn't version 1, needs the connection of the mode asked for.
func connect(ctx context.Context, path, mode string) (*sql.DB, error) {
	version, err := probe(ctx, path)
	switch code := sqliteCode(err); {
	case err == nil && version == v1Version && mode == "rw":
		return nil, errV1ReadOnly
	case err == nil && version == v1Version:
		return openV1(path)
	case code == codeReadOnly && headerVersion(path) == v1Version:
		return nil, errors.Wrap(err, "cdb schema 1 can't be read without changing it")
	case err != nil && (mode == "ro" || code != codeReadOnly && code != codeCannotOpen):
		return nil, err
	}
	return openFile(path, mode)
}

func probe(ctx context.Context, path string) (int64, error) {
	db, err := openFile(path, "ro")
	if err != nil {
		return 0, err
	}
	version, err := userVersion(ctx, db)
	return version, errors.CombineErrors(err, db.Close())
}

const (
	codeCannotOpen = 14
	codeReadOnly   = 8
)

func sqliteCode(err error) int {
	var sqlite interface{ Code() int }
	if !errors.As(err, &sqlite) {
		return 0
	}
	return sqlite.Code() & 0xff
}

// ! headerVersion is only for a file SQLite can't read and nothing is writing: closing the file drops the
// ! locks that this process's connections have on it.
func headerVersion(path string) int64 {
	const offset = 60
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var b [4]byte
	if _, err := f.ReadAt(b[:], offset); err != nil {
		return 0
	}
	return int64(binary.BigEndian.Uint32(b[:]))
}

// ! OpenQuickWrite is OpenQuick for changing a library that already exists. Its transactions take the
// ! write lock when they begin, so what they read can't change before they write. It rejects version 1.
func OpenQuickWrite(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "rw", func(ctx context.Context, db *sql.DB) error {
		if err := validateQuick(ctx, db); err != nil {
			return err
		}
		addOptionalIndexes(ctx, db)
		return nil
	})
}

func validateQuick(ctx context.Context, db *sql.DB) error {
	return errors.CombineErrors(CheckVersion(ctx, db), validateShape(ctx, db))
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
	version, err := userVersion(ctx, db)
	if err != nil {
		return err
	}
	var tables int64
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
	version, err := userVersion(ctx, db)
	if err != nil {
		return err
	}
	switch version {
	case Version:
	case v1Version:
		viewed, err := hasV1Views(ctx, db)
		if err != nil {
			return err
		}
		if !viewed {
			return errors.New("cdb schema 1 is only supported in a file opened by this package")
		}
	default:
		return errors.Errorf("unsupported cdb schema %d (supported %d and %d)", version, v1Version, Version)
	}
	var migration int64
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(version_id),0) FROM goose_db_version WHERE is_applied").Scan(&migration); err != nil {
		return err
	}
	if migration != version {
		return errors.Errorf("cdb schema/migration mismatch: %d/%d", version, migration)
	}
	return nil
}

func CheckWritable(ctx context.Context, db DBTX) error {
	version, err := userVersion(ctx, db)
	if err == nil && version == v1Version {
		err = errV1ReadOnly
	}
	return err
}

func userVersion(ctx context.Context, db DBTX) (int64, error) {
	var version int64
	err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	return version, err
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
	dsn, err := fileDSN(path, mode)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", dsn)
}

func fileDSN(path, mode string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	u := fileURL(absolute)
	q := pragmas()
	q.Set("mode", mode)
	if mode == "rw" {
		q.Set("_txlock", "immediate")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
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
