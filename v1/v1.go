// ! Package v1 reads CDB files of version 1 through temporary views that give them the tables and columns
// ! of version 2, so the queries of package v2 read them. It never changes a file.
package v1

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"sync"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

const Major int64 = 1

var (
	//go:embed shape.json
	shapeJSON []byte
	//go:embed views.sql
	views string
)

var expected = sync.OnceValues(func() (cdbfile.Shape, error) {
	var s cdbfile.Shape
	err := json.Unmarshal(shapeJSON, &s)
	return s, errors.Wrap(err, "cdb: version 1 shape")
})

// ! Open opens a library read-only and validates all of it.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, func(ctx context.Context, db *sql.DB) error {
		if err := checkShape(ctx, db); err != nil {
			return err
		}
		if err := cdbfile.CheckIntegrity(ctx, db); err != nil {
			return err
		}
		return v2.CheckInvariants(ctx, db)
	})
}

// ! OpenQuick opens a library read-only and checks its schema but not its data.
func OpenQuick(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, checkShape)
}

func open(ctx context.Context, path string, check func(context.Context, *sql.DB) error) (*sql.DB, error) {
	major, _, err := cdbfile.Probe(ctx, path)
	switch {
	case cdbfile.NeedsRepair(err) && cdbfile.HeaderVersion(path) == Major:
		return nil, errors.Wrapf(err, "%s: cdb version 1 can't be read without changing it", path)
	case err != nil:
		return nil, errors.Wrapf(err, "%s", path)
	case major != Major:
		return nil, errors.Newf("%s: cdb version %d, not %d", path, major, Major)
	}
	db, err := cdbfile.OpenViews(path, views)
	if err != nil {
		return nil, errors.Wrapf(err, "%s", path)
	}
	if err := check(ctx, db); err != nil {
		return nil, errors.Wrapf(errors.CombineErrors(err, db.Close()), "%s", path)
	}
	return db, nil
}

func checkShape(ctx context.Context, db *sql.DB) error {
	want, err := expected()
	if err != nil {
		return err
	}
	got, err := cdbfile.ReadShape(ctx, db)
	if err != nil {
		return err
	}
	return cdbfile.Match(want, got)
}
