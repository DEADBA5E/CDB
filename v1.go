package cdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	_ "embed"

	"github.com/cockroachdb/errors"
	"modernc.org/sqlite"
)

const v1Version int64 = 1

var errV1ReadOnly = errors.New("cdb schema 1 is read-only")

var (
	//go:embed v1/shape.json
	v1ShapeJSON []byte
	//go:embed v1/views.sql
	v1Views string
)

// ! v1Connector gives every connection temporary views that hide a version 1 file's tables behind the
// ! names and columns of the current version.
type v1Connector struct {
	driver.Connector
}

func (c v1Connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	execer, ok := conn.(driver.ExecerContext)
	if !ok {
		return nil, errors.CombineErrors(errors.Newf("cdb: %T cannot create views", conn), conn.Close())
	}
	if _, err := execer.ExecContext(ctx, v1Views, nil); err != nil {
		return nil, errors.CombineErrors(errors.Wrap(err, "cdb: version 1 views"), conn.Close())
	}
	return conn, nil
}

func openV1(path string) (*sql.DB, error) {
	dsn, err := fileDSN(path, "ro")
	if err != nil {
		return nil, err
	}
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(v1Connector{base}), nil
}

func hasV1Views(ctx context.Context, db DBTX) (bool, error) {
	var views int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_temp_schema WHERE type='view' AND name=?", TableTracks).Scan(&views)
	return views > 0, err
}
