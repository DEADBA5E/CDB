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

// ! v1Marker is a temporary view that only the views of a version 1 file make, so that they can't be
// ! mistaken for the views of an older version 2 file, which use the same table names.
const v1Marker = "cdb_version_1"

// ! viewConnector gives every connection temporary views that hide a file's tables behind the names
// ! and columns of the current version.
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

func openViews(path, views string) (*sql.DB, error) {
	dsn, err := fileDSN(path, "ro")
	if err != nil {
		return nil, err
	}
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(viewConnector{Connector: base, views: views}), nil
}

func openV1(path string) (*sql.DB, error) {
	return openViews(path, v1Views+"\nCREATE TEMP VIEW "+v1Marker+" AS SELECT 1;")
}

func hasV1Views(ctx context.Context, db DBTX) (bool, error) {
	var views int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_temp_schema WHERE type='view' AND name=?", v1Marker).Scan(&views)
	return views > 0, err
}
