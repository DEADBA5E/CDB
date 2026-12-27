package v2

import (
	"context"
	"database/sql"
	"embed"
	"io/fs"
	"strconv"
	"strings"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/cockroachdb/errors"
)

//go:embed migrations/*.sql
var embedded embed.FS

// ! migrationFiles holds the migrations folder, which tests replace with their own.
var migrationFiles fs.FS = embedded

type migration struct {
	minor int64
	sql   string
}

func migrations() ([]migration, error) {
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	var out []migration
	for i, name := range names {
		number, _, _ := strings.Cut(strings.TrimPrefix(name, "migrations/"), "_")
		minor, err := strconv.ParseInt(number, 10, 64)
		if err != nil || minor != int64(i) {
			return nil, errors.Newf("cdb: %s is not migration %d", name, i)
		}
		data, err := fs.ReadFile(migrationFiles, name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{minor: minor, sql: string(data)})
	}
	if len(out) == 0 {
		return nil, errors.New("cdb: no migrations")
	}
	return out, nil
}

// ! Minor is the latest minor version this package knows, the one it writes.
func Minor() (int64, error) {
	known, err := migrations()
	return int64(len(known)) - 1, err
}

// ! Migrate upgrades a library in place to the latest minor version, in one transaction that commits only
// ! if the result is valid, so one that fails is left as it was. One of a newer minor version is left alone.
func Migrate(ctx context.Context, path string) error {
	db, err := connect(ctx, path, "rw")
	if err != nil {
		return errors.Wrapf(err, "%s", path)
	}
	_, err = apply(ctx, db, false)
	return errors.Wrapf(errors.CombineErrors(err, db.Close()), "%s", path)
}

// ! MigrationStep is what one migration changes in a file, as SQLite's catalog tells it.
type MigrationStep struct {
	Changes []Change
	Minor   int64
}

// ! Bump is the version the step needs: minor, unless one of its changes needs a major version.
func (s MigrationStep) Bump() Bump {
	bump := MinorBump
	for _, c := range s.Changes {
		bump = max(bump, c.Bump())
	}
	return bump
}

// ! DryMigrate does what Migrate does to a library, under the same write lock, checks the result as
// ! Migrate does, and rolls it all back. It returns the file's minor version and what each pending
// ! migration would change. With a *MigrationError, the steps are those before the one that fails; with
// ! a *CommitError, they are all of them.
func DryMigrate(ctx context.Context, path string) (minor int64, steps []MigrationStep, err error) {
	db, err := connect(ctx, path, "rw")
	if err != nil {
		return 0, nil, errors.Wrapf(err, "%s", path)
	}
	defer db.Close()
	minor, steps, err = dryApply(ctx, db)
	return minor, steps, errors.Wrapf(err, "%s", path)
}

func dryApply(ctx context.Context, db *sql.DB) (minor int64, steps []MigrationStep, err error) {
	known, err := migrations()
	if err != nil {
		return 0, nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return 0, nil, errors.Wrap(err, "cdb: migrate")
	}
	defer func() {
		_, rollback := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		err = errors.CombineErrors(err, rollback)
	}()
	major, minor, err := cdbfile.Version(ctx, conn)
	if err != nil {
		return 0, nil, err
	}
	if major != Major {
		return 0, nil, versionError(major)
	}
	if minor+1 >= int64(len(known)) {
		return minor, nil, nil
	}
	steps, err = runPending(ctx, conn, known[minor+1:], true)
	return minor, steps, err
}

// ! MigrationError is a migration whose SQL fails on a file.
type MigrationError struct {
	Err   error
	Minor int64
}

func (e *MigrationError) Error() string {
	return strconv.FormatInt(Major, 10) + "." + strconv.FormatInt(e.Minor, 10) + ": FAILS: " + e.Err.Error()
}

func (e *MigrationError) Unwrap() error { return e.Err }

// ! CommitError is a migrated file that fails the checks made before the commit, which then never happens.
type CommitError struct{ Err error }

func (e *CommitError) Error() string { return "would not commit: " + e.Err.Error() }

func (e *CommitError) Unwrap() error { return e.Err }

// ! runPending runs pending on conn, within its transaction, and checks the result. With label, it
// ! reads SQLite's catalog around each migration to tell what it changes, including those that ran
// ! before one that fails.
func runPending(ctx context.Context, conn *sql.Conn, pending []migration, label bool) ([]MigrationStep, error) {
	var steps []MigrationStep
	for _, m := range pending {
		var before catalog
		if label {
			var err error
			if before, err = readCatalog(ctx, conn); err != nil {
				return steps, err
			}
		}
		if _, err := conn.ExecContext(ctx, m.sql); err != nil {
			return steps, &MigrationError{Err: err, Minor: m.minor}
		}
		if label {
			after, err := readCatalog(ctx, conn)
			if err != nil {
				return steps, err
			}
			steps = append(steps, MigrationStep{Changes: before.diff(after), Minor: m.minor})
		}
	}
	if err := Validate(ctx, conn); err != nil {
		return steps, &CommitError{Err: err}
	}
	if err := CheckWritable(ctx, conn); err != nil {
		return steps, &CommitError{Err: err}
	}
	return steps, nil
}

// ! create makes the schema in an empty file and reports whether it did.
func create(ctx context.Context, db *sql.DB) (bool, error) {
	if empty, err := isEmpty(ctx, db); err != nil || !empty {
		return false, err
	}
	return apply(ctx, db, true)
}

func isEmpty(ctx context.Context, db DBTX) (bool, error) {
	major, _, err := cdbfile.Version(ctx, db)
	if err != nil || major != 0 {
		return false, err
	}
	var tables int64
	err = db.QueryRowContext(ctx, "SELECT count(*) FROM main.sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables)
	return tables == 0, err
}

// ! apply takes the write lock before it reads the version, so that of several processes only one creates
// ! or migrates a file, and no connection sees it halfway. One that is creating leaves a file that
// ! another process made in the meantime alone.
func apply(ctx context.Context, db *sql.DB, creating bool) (applied bool, err error) {
	known, err := migrations()
	if err != nil {
		return false, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return false, errors.Wrap(err, "cdb: migrate")
	}
	done := context.WithoutCancel(ctx)
	defer func() {
		if err != nil || !applied {
			_, rollback := conn.ExecContext(done, "ROLLBACK")
			applied, err = false, errors.CombineErrors(err, rollback)
		}
	}()
	next := int64(0)
	if empty, err := isEmpty(ctx, conn); err != nil {
		return false, err
	} else if creating && !empty {
		return false, nil
	} else if !empty {
		major, minor, err := cdbfile.Version(ctx, conn)
		if err != nil {
			return false, err
		}
		if major != Major {
			return false, versionError(major)
		}
		next = minor + 1
	} else if !creating {
		return false, versionError(0)
	}
	if next >= int64(len(known)) {
		return false, nil
	}
	if _, err := runPending(ctx, conn, known[next:], false); err != nil {
		return false, err
	}
	if _, err := conn.ExecContext(done, "COMMIT"); err != nil {
		return false, errors.Wrap(err, "cdb: migrate")
	}
	return true, nil
}
