package cdbtest

import (
	"context"
	"database/sql"
	"os"
	"path"
	"path/filepath"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
)

// ! Drive writes the library that Shared made in a folder to a drive for players, with only the databases at these
// ! paths: pdb.Path, onelib.LibraryPath or both.
func Drive(ctx context.Context, db *sql.DB, music, drive string, databases ...string) error {
	lib, err := cdb.Load(ctx, db)
	if err != nil {
		return errors.Wrap(err, "cdbtest")
	}
	files := map[string][]byte{}
	for _, t := range SharedTracks() {
		if files[t.File], err = os.ReadFile(filepath.Join(music, filepath.FromSlash(t.File))); err != nil {
			return errors.Wrap(err, "cdbtest")
		}
	}
	cues := map[string][]anlz.Cue{}
	for _, c := range lib.Cues {
		cues[c.AnalysisUuid] = append(cues[c.AnalysisUuid], anlz.FromCDB(c))
	}
	for i, f := range lib.AnalysisFiles {
		p := path.Join("PIONEER/USBANLZ", f.AnalysisUuid, "ANLZ0000."+f.Kind)
		if files[p], err = anlz.Rewrite(f.Data, f.Kind, "/x", cues[f.AnalysisUuid], nil); err != nil {
			return err
		}
		lib.AnalysisFiles[i].Path = &p
	}
	var catalog string
	for _, c := range lib.Catalogs {
		if c.Kind == "folder" {
			catalog = c.Uuid
		}
	}
	tables, _, err := onelib.FromCDB(lib, catalog)
	if err != nil {
		return err
	}
	for _, database := range databases {
		if database == onelib.LibraryPath {
			continue
		}
		if files[database], err = pdb.Build(tables); err != nil {
			return err
		}
	}
	for name, b := range files {
		file := filepath.Join(drive, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return errors.Wrap(err, "cdbtest")
		}
		if err := os.WriteFile(file, b, 0o644); err != nil {
			return errors.Wrap(err, "cdbtest")
		}
	}
	for _, database := range databases {
		if database == onelib.LibraryPath {
			file := filepath.Join(drive, filepath.FromSlash(database))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				return errors.Wrap(err, "cdbtest")
			}
			return onelib.WriteFile(ctx, file, tables)
		}
	}
	return nil
}
