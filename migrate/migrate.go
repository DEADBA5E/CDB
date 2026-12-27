// ! Package migrate converts a library from one major version of the CDB format to the next. To upgrade a
// ! library to the latest minor version of its major version, use Migrate of that version's package.
package migrate

import (
	"context"
	"database/sql"
	_ "embed"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	v1 "github.com/DEADBA5E/CDB/v1"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

//go:embed v1_to_v2.sql
var v1ToV2 string

// ! V1ToV2 writes a version 2 copy of the version 1 library src to dst, which must not exist yet. It never
// ! changes src, and leaves no dst when it fails. SQLite leaves empty -wal and -shm files beside a src that
// ! is in WAL mode, and can't read one from a read-only disk.
func V1ToV2(ctx context.Context, src, dst string) error {
	if err := absent(dst); err != nil {
		return err
	}
	from, err := v1.Open(ctx, src)
	if err != nil {
		return err
	}
	if err := from.Close(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(dst), ".cdb-migrate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	made := filepath.Join(dir, "new.cdb")
	to, err := v2.Open(ctx, made)
	if err != nil {
		return err
	}
	if err := errors.CombineErrors(copyV1(ctx, src, to), to.Close()); err != nil {
		return errors.Wrapf(err, "%s", src)
	}
	return publish(made, dst)
}

// ! publish links the file, which fails if dst was made in the meantime, unlike a rename. Some disks, such
// ! as exFAT ones, have no links.
func publish(made, dst string) error {
	if err := os.Link(made, dst); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := absent(dst); err != nil {
		return err
	}
	return os.Rename(made, dst)
}

func absent(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = errors.Wrapf(fs.ErrExist, "%s", path)
	}
	return err
}

func copyV1(ctx context.Context, src string, to *sql.DB) error {
	dsn, err := cdbfile.DSN(src, "ro")
	if err != nil {
		return err
	}
	conn, err := to.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH ? AS v1", dsn); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, v1ToV2); err != nil {
		return err
	}
	if err := v2.Validate(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
