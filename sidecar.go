package cdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/cockroachdb/errors"
)

var trackTables = []string{"analyses", "cues", "assets"}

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
	tmp := path + ".tmp"
	for _, p := range []string{tmp, tmp + "-wal", tmp + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return errors.Wrap(err, "cdb: sidecar")
		}
	}
	defer os.Remove(tmp)
	if err := writeLibrary(ctx, tmp, side); err != nil {
		return err
	}
	return errors.Wrap(os.Rename(tmp, path), "cdb: sidecar")
}

func writeLibrary(ctx context.Context, path string, lib Library) error {
	conn, err := Open(ctx, path)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer tx.Rollback()
	if err := Save(ctx, tx, lib); err != nil {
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
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS side", path); err != nil {
		return errors.Wrap(err, "cdb: sidecar attach")
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE side")
	var mainVersion, sideVersion, tracks int64
	err = conn.QueryRowContext(ctx, "SELECT (SELECT max(version_id) FROM main.goose_db_version), (SELECT max(version_id) FROM side.goose_db_version), (SELECT count(*) FROM side.tracks)").Scan(&mainVersion, &sideVersion, &tracks)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar version")
	}
	if sideVersion != mainVersion {
		return errors.Newf("cdb: sidecar schema version %d; want %d", sideVersion, mainVersion)
	}
	if tracks != 1 {
		return errors.Newf("cdb: sidecar has %d tracks; want 1", tracks)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: sidecar")
	}
	defer tx.Rollback()
	for _, table := range []string{"artists", "albums", "tracks"} {
		if err := mergeTable(ctx, tx, table, "true", "true"); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		"DELETE FROM main.track_artists WHERE track_uuid IN (SELECT uuid FROM side.tracks)",
		"INSERT INTO main.track_artists (artist_uuid, position, role, track_uuid) SELECT artist_uuid, position, role, track_uuid FROM side.track_artists WHERE track_uuid IN (SELECT uuid FROM side.tracks) ORDER BY rowid",
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return errors.Wrap(err, "cdb: sidecar track artists")
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE main.analyses SET selected = 0 WHERE track_uuid IN (SELECT uuid FROM side.tracks)"); err != nil {
		return errors.Wrap(err, "cdb: sidecar analyses")
	}
	for _, table := range trackTables {
		stmt := fmt.Sprintf("DELETE FROM main.%[1]s WHERE track_uuid IN (SELECT uuid FROM side.tracks) AND uuid NOT IN (SELECT uuid FROM side.%[1]s)", table)
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return errors.Wrapf(err, "cdb: sidecar prune %s", table)
		}
		if err := mergeTable(ctx, tx, table, "track_uuid IN (SELECT uuid FROM side.tracks)", "track_uuid = excluded.track_uuid"); err != nil {
			return err
		}
	}
	return errors.Wrap(tx.Commit(), "cdb: sidecar")
}

func mergeTable(ctx context.Context, tx *sql.Tx, table, where, owned string) error {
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
	stmt := fmt.Sprintf("INSERT INTO main.%[1]s (%[2]s) SELECT %[2]s FROM side.%[1]s WHERE %[4]s ORDER BY rowid ON CONFLICT (uuid) DO UPDATE SET %[3]s WHERE %[5]s", table, list, strings.Join(sets, ", "), where, owned)
	_, err = tx.ExecContext(ctx, stmt)
	return errors.Wrapf(err, "cdb: sidecar merge %s", table)
}
