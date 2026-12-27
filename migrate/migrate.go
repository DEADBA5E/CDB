// ! Package migrate converts a library from one major version of the CDB format to the next. To upgrade a
// ! library to the latest minor version of its major version, use Migrate of that version's package.
package migrate

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	v1 "github.com/DEADBA5E/CDB/v1"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

// ! v1Tables are the tables V1ToV2 copies. It leaves out activity_changes, whose rows hold the column names
// ! and integer IDs of version 1.
var v1Tables = []string{
	v2.TableCatalogs, v2.TableCatalogFiles, v2.TableArtists, v2.TableAlbums, v2.TableTracks, v2.TableArtworkFiles,
	v2.TableAnalyses, v2.TableAnalysisFiles, v2.TableBeats, v2.TableCues, v2.TablePhrases, v2.TableVBRInfo, v2.TableWaveforms,
	v2.TableCatalogTracks, v2.TableCatalogPlaylists, v2.TableCatalogPlaylistTracks, v2.TableActivities,
}

// ! V1ToV2 writes a version 2 copy of the version 1 library src to dst, which must not exist yet. It never
// ! changes src, and leaves no dst when it fails.
func V1ToV2(ctx context.Context, src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return errors.Wrapf(fs.ErrExist, "%s", dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	from, err := v1.Open(ctx, src)
	if err != nil {
		return err
	}
	defer from.Close()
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
	if err := errors.CombineErrors(copyAll(ctx, from, to), to.Close()); err != nil {
		return errors.Wrapf(err, "%s", src)
	}
	return os.Rename(made, dst)
}

func copyAll(ctx context.Context, from, to *sql.DB) error {
	read, err := from.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer read.Rollback()
	write, err := to.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer write.Rollback()
	if _, err := write.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON; DELETE FROM catalogs"); err != nil {
		return err
	}
	ids := uuids{}
	for _, table := range v1Tables {
		if err := copyTable(ctx, read, write, table, ids); err != nil {
			return errors.Wrapf(err, "copy %s", table)
		}
	}
	if err := v2.Validate(ctx, write); err != nil {
		return err
	}
	return write.Commit()
}

func copyTable(ctx context.Context, from, to *sql.Tx, table string, ids uuids) error {
	names, err := columnNames(ctx, to, table)
	if err != nil {
		return err
	}
	columns := make([]string, len(names))
	values, pointers := make([]any, len(names)), make([]any, len(names))
	for i, name := range names {
		columns[i], pointers[i] = cdbfile.Ident(name), &values[i]
	}
	list := strings.Join(columns, ", ")
	rows, err := from.QueryContext(ctx, "SELECT "+list+" FROM "+cdbfile.Ident(table)+" ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	insert, err := to.PrepareContext(ctx, "INSERT INTO "+cdbfile.Ident(table)+" ("+list+") VALUES (?"+strings.Repeat(", ?", len(names)-1)+")")
	if err != nil {
		return err
	}
	defer insert.Close()
	for rows.Next() {
		if err := rows.Scan(pointers...); err != nil {
			return err
		}
		for i, name := range names {
			if id, ok := values[i].(string); ok && (name == "uuid" || strings.HasSuffix(name, "_uuid")) {
				values[i] = ids.replace(id)
			}
		}
		if _, err := insert.ExecContext(ctx, values...); err != nil {
			return err
		}
	}
	return rows.Err()
}

func columnNames(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// ! uuids gives a new UUID to each one that the views of version 1 make from an integer ID, which would be
// ! the same in every converted library, and to the main catalog.
type uuids map[string]string

func (u uuids) replace(id string) string {
	if id != "main" && !strings.HasPrefix(id, "00000000-0000-8000-800") {
		return id
	}
	if u[id] == "" {
		u[id] = v2.NewUUID()
	}
	return u[id]
}
