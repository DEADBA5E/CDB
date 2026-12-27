package cdb

import (
	"context"
	"database/sql"
	"io/fs"
	"strconv"
	"strings"
	"sync"

	"github.com/cockroachdb/errors"
)

// ! ErrNeedsMigration marks a version 2 file that lacks migrations this package knows. Opening it for
// ! writing applies them.
var ErrNeedsMigration = errors.New("cdb library needs migration; run cdb migrate, or open it for writing")

type migration struct {
	up      string
	version int64
}

var (
	migrationMu     sync.Mutex
	migrationSource fs.FS
)

// ! migrationFiles is the folder of migrations, which tests replace with their own.
func migrationFiles() fs.FS {
	migrationMu.Lock()
	defer migrationMu.Unlock()
	if migrationSource == nil {
		migrationSource, _ = fs.Sub(migrations, "migrations")
	}
	return migrationSource
}

func knownMigrations() ([]migration, error) {
	files := migrationFiles()
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, name := range names {
		number, _, _ := strings.Cut(name, "_")
		version, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			return nil, errors.Wrapf(err, "cdb: migration %s", name)
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		_, up, ok := strings.Cut(string(data), "-- +goose Up\n")
		if !ok {
			return nil, errors.Errorf("cdb: migration %s has no up section", name)
		}
		up, _, _ = strings.Cut(up, "-- +goose Down\n")
		out = append(out, migration{up: up, version: version})
	}
	return out, nil
}

func head() (int64, error) {
	known, err := knownMigrations()
	if err != nil || len(known) == 0 {
		return 0, errors.CombineErrors(err, errors.New("cdb: no migrations"))
	}
	return known[len(known)-1].version, nil
}

func Level(ctx context.Context, db DBTX) (int64, error) {
	var level int64
	err := db.QueryRowContext(ctx, "SELECT coalesce(max(version_id),0) FROM goose_db_version WHERE is_applied").Scan(&level)
	return level, err
}

func behind(ctx context.Context, db DBTX) (bool, error) {
	if version, err := userVersion(ctx, db); err != nil || version != Version {
		return false, err
	}
	level, err := Level(ctx, db)
	if err != nil {
		return false, err
	}
	latest, err := head()
	return level < latest, err
}

func migrateUp(ctx context.Context, db *sql.DB) (bool, error) {
	known, err := knownMigrations()
	if err != nil {
		return false, err
	}
	return applyMigrations(ctx, db, known)
}

// ! gooseTable is the table goose keeps its applied migrations in, as goose creates it.
const gooseTable = `CREATE TABLE goose_db_version (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                version_id INTEGER NOT NULL,
                is_applied INTEGER NOT NULL,
                tstamp TIMESTAMP DEFAULT (datetime('now'))
        )`

// ! applyMigrations applies the ones past the file's level in one transaction, creating the file's
// ! schema when it is empty, and commits only if the result passes Validate: version, shape, integrity
// ! and invariants. No other connection sees a partial level, and a file that fails is left as it was.
// ! It takes the write lock before reading the level, so a file another process migrated or created
// ! first is left alone, and then it reports that it applied nothing.
func applyMigrations(ctx context.Context, db *sql.DB, known []migration) (bool, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return false, errors.Wrap(err, "cdb: migrate")
	}
	applied := false
	err = func() error {
		if err := createVersions(ctx, conn); err != nil {
			return err
		}
		level, err := Level(ctx, conn)
		if err != nil {
			return err
		}
		for _, m := range known {
			if m.version <= level {
				continue
			}
			if _, err := conn.ExecContext(ctx, m.up); err != nil {
				return errors.Wrapf(err, "cdb: migration %d", m.version)
			}
			if _, err := conn.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)", m.version); err != nil {
				return err
			}
			applied = true
		}
		if !applied {
			return nil
		}
		return Validate(ctx, conn)
	}()
	if err != nil || !applied {
		_, rollback := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		return false, errors.CombineErrors(err, rollback)
	}
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "COMMIT"); err != nil {
		_, rollback := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		return false, errors.Wrap(errors.CombineErrors(err, rollback), "cdb: migrate")
	}
	return true, nil
}

// ! createVersions makes goose's table of applied migrations in an empty file. A file with tables but
// ! no such table isn't a CDB file.
func createVersions(ctx context.Context, conn *sql.Conn) error {
	var versions, tables int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FILTER (WHERE name = 'goose_db_version'), count(*) FROM main.sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").Scan(&versions, &tables); err != nil {
		return err
	}
	if versions == 1 {
		return nil
	}
	if version, err := userVersion(ctx, conn); err != nil || tables != 0 || version != 0 {
		return errors.CombineErrors(err, errors.New("cdb: not a cdb file"))
	}
	_, err := conn.ExecContext(ctx, gooseTable+"; INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 1)")
	return err
}

// ! ErrTooNew marks a file that a migration this package doesn't know made unreadable to older code,
// ! such as one that moved data to a new column.
var ErrTooNew = errors.New("cdb library needs a newer cdb to read it")

// ! MinReaderLevel is the lowest level of code that reads the file correctly, which a migration that
// ! changes where or how existing data must be read raises to its own level. A file without the meta
// ! table, or without its row, has 0.
func MinReaderLevel(ctx context.Context, db DBTX) (int64, error) {
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM main.sqlite_schema WHERE type = 'table' AND name = 'meta'").Scan(&tables); err != nil || tables == 0 {
		return 0, err
	}
	var level int64
	err := db.QueryRowContext(ctx, "SELECT coalesce(max(min_reader_level), 0) FROM main.meta").Scan(&level)
	return level, err
}

func checkReaderLevel(ctx context.Context, db DBTX) error {
	needs, err := MinReaderLevel(ctx, db)
	if err != nil {
		return err
	}
	latest, err := head()
	if err != nil {
		return err
	}
	if needs > latest {
		return errors.Wrapf(ErrTooNew, "it needs migration %d, and this one knows up to %d", needs, latest)
	}
	return nil
}

// ! Backup writes a compacted copy of the library at path to dest, which must not exist yet.
func Backup(ctx context.Context, path, dest string) error {
	db, err := openFile(path, "ro")
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", dest)
	return errors.Wrapf(errors.CombineErrors(err, db.Close()), "cdb: back up %s", path)
}
