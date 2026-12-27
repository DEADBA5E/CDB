// ! Package cdbfile holds what every major version of a CDB file shares: opening the SQLite file and
// ! reading its version and shape.
package cdbfile

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/cockroachdb/errors"
	"modernc.org/sqlite"
)

const (
	codeCannotOpen = 14
	codeReadOnly   = 8
)

var memoryID atomic.Uint64

type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func Open(path, mode string) (*sql.DB, error) {
	dsn, err := DSN(path, mode)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", dsn)
}

func OpenMemory() (*sql.DB, error) {
	q := pragmas()
	q.Set("cache", "shared")
	q.Set("mode", "memory")
	return sql.Open("sqlite", fmt.Sprintf("file:cdb-memory-%d?%s", memoryID.Add(1), q.Encode()))
}

// ! viewConnector gives every connection temporary views that hide a file's tables behind the names and
// ! columns of a newer version.
type viewConnector struct {
	driver.Connector
	views string
}

func (c viewConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	execer, ok := conn.(driver.ExecerContext)
	if !ok {
		return nil, errors.CombineErrors(errors.Newf("cdb: %T cannot create views", conn), conn.Close())
	}
	if _, err := execer.ExecContext(ctx, c.views, nil); err != nil {
		return nil, errors.CombineErrors(errors.Wrap(err, "cdb: views"), conn.Close())
	}
	return conn, nil
}

// ! OpenViews opens a file read-only and runs views, which make temporary views, on each connection.
func OpenViews(path, views string) (*sql.DB, error) {
	dsn, err := DSN(path, "ro")
	if err != nil {
		return nil, err
	}
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(viewConnector{Connector: base, views: views}), nil
}

// ! Probe reads the version through a read-only connection, since closing a writable one can merge a
// ! leftover write-ahead log into the file.
func Probe(ctx context.Context, path string) (major, minor int64, err error) {
	db, err := Open(path, "ro")
	if err != nil {
		return 0, 0, err
	}
	major, minor, err = Version(ctx, db)
	return major, minor, errors.CombineErrors(err, db.Close())
}

// ! Version is the user_version of a file and the highest minor version in its schema_versions table,
// ! or 0 without one. It fails if a version 2 file skips a minor version, since it then lacks what that adds.
func Version(ctx context.Context, db Queryer) (major, minor int64, err error) {
	if err := db.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&major); err != nil {
		return 0, 0, err
	}
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM main.sqlite_schema WHERE type='table' AND name='schema_versions'").Scan(&tables); err != nil || tables == 0 {
		return major, 0, err
	}
	var complete bool
	err = db.QueryRowContext(ctx, "SELECT coalesce(max(minor),0),count(*)=coalesce(max(minor),0) AND coalesce(min(minor),1)=1 FROM main.schema_versions").Scan(&minor, &complete)
	if err == nil && major == 2 && !complete {
		err = errors.Newf("cdb: schema_versions has minor version %d but not every one from 1 to it", minor)
	}
	return major, minor, err
}

// ! IsMissing reports whether a read-only open failed because the file isn't there or can't be opened.
func IsMissing(err error) bool { return sqliteCode(err) == codeCannotOpen }

// ! NeedsRepair reports whether a read-only open failed because an interrupted write must be undone first.
func NeedsRepair(err error) bool { return sqliteCode(err) == codeReadOnly }

func sqliteCode(err error) int {
	var sqlite interface{ Code() int }
	if !errors.As(err, &sqlite) {
		return 0
	}
	return sqlite.Code() & 0xff
}

// ! HeaderVersion is only for a file SQLite can't read and nothing is writing: closing the file drops the
// ! locks that this process's connections have on it.
func HeaderVersion(path string) int64 {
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

func CheckIntegrity(ctx context.Context, db Queryer) error {
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA main.quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.Errorf("cdb integrity check: %s", result)
	}
	rows, err := db.QueryContext(ctx, "PRAGMA main.foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("cdb contains invalid foreign key references")
	}
	return rows.Err()
}

func Ident(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func DSN(path, mode string) (string, error) {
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
