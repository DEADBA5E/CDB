package pdb

import (
	"context"
	"os"
	"path/filepath"

	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/drive"
	"github.com/DEADBA5E/CDB/onelib"
	cdb "github.com/DEADBA5E/CDB/v2"
)

const CatalogKind = "pdb"

// ! Source is the export.pdb of the drive mounted at Root. It gives the same library as the drive's OneLibrary, as far as
// ! older players know it. Unlike ReadAll, it fails on a database that it can read only part of.
type Source struct{ Root string }

func (s Source) Read(ctx context.Context) (cdb.Library, importer.Report, error) {
	b, err := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(Path)))
	if err != nil {
		return cdb.Library{}, importer.Report{}, errors.Wrap(err, "pdb")
	}
	t, damaged, err := readAll(b, true)
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	lib, report, err := onelib.ToCDB(ctx, t, os.DirFS(s.Root))
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	report.Damaged = damaged
	return lib, report, drive.Locate(&lib, s.Root, Path, CatalogKind)
}
