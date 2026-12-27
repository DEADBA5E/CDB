// ! Package v2 reads and writes CDB files of version 2, at any minor version.
package v2

import (
	"context"
	"database/sql"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/cockroachdb/errors"
)

const Major int64 = 2

var (
	// ! ErrNeedsMigration marks a file of an older minor version than this package writes. Migrate upgrades it.
	ErrNeedsMigration = errors.New("cdb library needs migration; run cdb migrate")
	// ! ErrVersion marks a file of another major version.
	ErrVersion = errors.New("unsupported cdb version")
)

// ! Open opens a library to read and write, making it at the latest minor version if there is none. It
// ! never migrates one: an older minor version fails with ErrNeedsMigration.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "rwc", func(ctx context.Context, db *sql.DB) error {
		if made, err := create(ctx, db); err != nil || made {
			return err
		}
		if err := CheckWritable(ctx, db); err != nil {
			return err
		}
		return Validate(ctx, db)
	})
}

// ! OpenReadOnly opens a library of any minor version. The columns that an older one lacks have
// ! their default, or NULL.
func OpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "ro", func(ctx context.Context, db *sql.DB) error { return Validate(ctx, db) })
}

// ! OpenQuick opens a library read-only and checks its version and schema but not its data, for
// ! readers that open a file often. OpenReadOnly validates all of it.
func OpenQuick(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "ro", validateQuick)
}

// ! OpenQuickWrite is OpenQuick for changing a library that already exists. Its transactions take the
// ! write lock when they begin, so what they read can't change before they write.
func OpenQuickWrite(ctx context.Context, path string) (*sql.DB, error) {
	return open(ctx, path, "rw", func(ctx context.Context, db *sql.DB) error {
		if err := CheckWritable(ctx, db); err != nil {
			return err
		}
		return validateQuick(ctx, db)
	})
}

func OpenMemory(ctx context.Context) (*sql.DB, error) {
	db, err := cdbfile.OpenMemory()
	if err != nil {
		return nil, err
	}
	if _, err := create(ctx, db); err != nil {
		return nil, errors.CombineErrors(err, db.Close())
	}
	return db, nil
}

func open(ctx context.Context, path, mode string, check func(context.Context, *sql.DB) error) (*sql.DB, error) {
	db, err := connect(ctx, path, mode)
	if err != nil {
		return nil, errors.Wrapf(err, "%s", path)
	}
	if err := check(ctx, db); err != nil {
		return nil, errors.Wrapf(errors.CombineErrors(err, db.Close()), "%s", path)
	}
	return db, nil
}

// ! connect checks the version before it opens a file to write, so that a file of another major version
// ! never changes. Only a file that is missing, or that an interrupted write left to repair, is opened
// ! to write without having been read.
func connect(ctx context.Context, path, mode string) (*sql.DB, error) {
	major, minor, err := cdbfile.Probe(ctx, path)
	if cdbfile.NeedsRepair(err) {
		if header := cdbfile.HeaderVersion(path); header != 0 && header != Major {
			return nil, versionError(header)
		}
	}
	switch {
	case err != nil && (mode == "ro" || !cdbfile.NeedsRepair(err) && !cdbfile.IsMissing(err)):
		return nil, err
	case err == nil && major != Major && (major != 0 || mode != "rwc"):
		return nil, versionError(major)
	case err == nil && mode == "ro":
		return openMinor(ctx, path, minor)
	}
	return cdbfile.Open(path, mode)
}

func versionError(major int64) error {
	if major == 1 {
		return errors.Wrap(ErrVersion, "cdb version 1 is read-only; cdb migrate -o makes a version 2 copy")
	}
	return errors.Wrapf(ErrVersion, "version %d, not %d", major, Major)
}

func CheckVersion(ctx context.Context, db DBTX) error {
	major, _, err := cdbfile.Version(ctx, db)
	if err == nil && major != Major {
		err = versionError(major)
	}
	return err
}

// ! CheckWritable reports why this package can't write to a library, if it can't: it has another major
// ! version, or an older minor version.
func CheckWritable(ctx context.Context, db DBTX) error {
	major, minor, err := cdbfile.Version(ctx, db)
	if err != nil {
		return err
	}
	if major != Major {
		return versionError(major)
	}
	latest, err := Minor()
	if err == nil && minor < latest {
		err = errors.Wrapf(ErrNeedsMigration, "version %d.%d, not %d.%d", major, minor, Major, latest)
	}
	return err
}

func validateQuick(ctx context.Context, db *sql.DB) error {
	if err := CheckVersion(ctx, db); err != nil {
		return err
	}
	return validateShape(ctx, db)
}

func Validate(ctx context.Context, db DBTX) error {
	if err := CheckVersion(ctx, db); err != nil {
		return err
	}
	if err := validateShape(ctx, db); err != nil {
		return err
	}
	if err := cdbfile.CheckIntegrity(ctx, db); err != nil {
		return err
	}
	return CheckInvariants(ctx, db)
}
