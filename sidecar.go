package cdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/cockroachdb/errors"
)

var sidecarTables = []string{"tracks", "analyses", "cues", "assets"}

func SidecarPath(audioPath string) string {
	return audioPath + ".cdb"
}

func WriteSidecar(ctx context.Context, db DBTX, trackUUID, path string) error {
	lib, err := Load(ctx, db)
	if err != nil {
		return err
	}
	side := lib.Track(trackUUID)
	if len(side.Tracks) == 0 {
		return errors.Newf("cdb: sidecar: no track %s", trackUUID)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "cdb: sidecar")
	}
	conn, err := Open(ctx, path+"?_txlock=immediate")
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer tx.Rollback()
	if err := Save(ctx, tx, side); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	_, err = conn.ExecContext(ctx, "PRAGMA journal_mode = DELETE")
	return errors.Wrap(err, "cdb: sidecar")
}

func ReadSidecar(ctx context.Context, db *sql.DB, path string) error {
	if _, err := os.Stat(path); err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	side, err := Open(ctx, path)
	if err != nil {
		return err
	}
	side.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS side", path); err != nil {
		return errors.Wrap(err, "cdb: sidecar attach")
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE side")
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer tx.Rollback()
	if err := mergeTable(ctx, tx, "tracks"); err != nil {
		return err
	}
	for _, table := range sidecarTables[1:] {
		stmt := fmt.Sprintf("DELETE FROM main.%[1]s WHERE track_uuid IN (SELECT uuid FROM side.tracks) AND uuid NOT IN (SELECT uuid FROM side.%[1]s)", table)
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return errors.Wrapf(err, "cdb: sidecar prune %s", table)
		}
		if err := mergeTable(ctx, tx, table); err != nil {
			return err
		}
	}
	return errors.Wrap(tx.Commit(), "cdb: sidecar")
}

func mergeTable(ctx context.Context, tx *sql.Tx, table string) error {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return errors.Wrapf(err, "cdb: sidecar %s", table)
	}
	var cols, sets []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return errors.Wrapf(err, "cdb: sidecar %s", table)
		}
		quoted := `"` + name + `"`
		cols = append(cols, quoted)
		if name != "uuid" {
			sets = append(sets, quoted+" = excluded."+quoted)
		}
	}
	rows.Close()
	list := strings.Join(cols, ", ")
	stmt := fmt.Sprintf("INSERT INTO main.%[1]s (%[2]s) SELECT %[2]s FROM side.%[1]s WHERE true ORDER BY rowid ON CONFLICT (uuid) DO UPDATE SET %[3]s", table, list, strings.Join(sets, ", "))
	_, err = tx.ExecContext(ctx, stmt)
	return errors.Wrapf(err, "cdb: sidecar merge %s", table)
}
