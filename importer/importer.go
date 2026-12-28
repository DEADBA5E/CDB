// ! Package importer brings the libraries of other DJ software into CDB. Every one of them is a Source.
package importer

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DEADBA5E/CDB/internal/convert"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

var (
	ErrHasTracks = errors.New("already has tracks")
	ErrImported  = errors.New("already imported")
)

// ! A Source is a library to import. Read returns all of it that CDB can hold as one new catalog, whose SourceUri says
// ! where it came from, and reports the rest. It changes nothing, and leaves out what is damaged where it can.
type Source interface {
	Read(ctx context.Context) (cdb.Library, Report, error)
}

// ! A Checker is a Source that can refuse to save the library it read. It is asked once the library is known to be new.
type Checker interface {
	Check(lib cdb.Library) error
}

// ! A Report is what an import left out, and what it imported without its file. Damaged counts the values that were
// ! unreadable, and so left out or repaired. Analyses says where the selected analysis of each track came from, for
// ! a source that has more than one.
type Report struct {
	Analyses Groups
	Damaged  int
	NoFile   Groups
	Skipped  Groups
}

type Groups []Group

// ! A Group lists things of one kind, which One and Many name, such as podcast and podcasts.
type Group struct {
	Items []string
	Many  string
	One   string
}

func (g Group) String() string {
	if len(g.Items) == 1 {
		return "1 " + g.One
	}
	return fmt.Sprintf("%d %s", len(g.Items), g.Many)
}

func (g *Groups) Add(one, many string, items ...string) {
	if len(items) == 0 {
		return
	}
	i := slices.IndexFunc(*g, func(k Group) bool { return k.Many == many })
	if i < 0 {
		*g = append(*g, Group{Items: slices.Clone(items), Many: many, One: one})
		return
	}
	(*g)[i].Items = append((*g)[i].Items, items...)
}

// ! Import saves a source into db, which must have no tracks yet, because each track of a source becomes a new one.
func Import(ctx context.Context, db *sql.DB, src Source) (cdb.Catalog, Report, error) {
	if err := cdb.CheckWritable(ctx, db); err != nil {
		return cdb.Catalog{}, Report{}, errors.Wrap(err, "import")
	}
	lib, report, err := src.Read(ctx)
	if err != nil {
		return cdb.Catalog{}, Report{}, err
	}
	if len(lib.Catalogs) != 1 {
		return cdb.Catalog{}, Report{}, errors.Newf("import: %d catalogs from one source", len(lib.Catalogs))
	}
	catalog := lib.Catalogs[0]
	if err := checkNew(ctx, db, catalog); err != nil {
		return cdb.Catalog{}, Report{}, err
	}
	if err := checkEmpty(ctx, db, catalog); err != nil {
		return cdb.Catalog{}, Report{}, err
	}
	if c, ok := src.(Checker); ok {
		if err := c.Check(lib); err != nil {
			return cdb.Catalog{}, Report{}, err
		}
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return cdb.Catalog{}, Report{}, err
	}
	return catalog, report, nil
}

// ! checkNew compares what is before the fragment of the SourceUri, which is the file, and then the fragment, which is the
// ! id that some libraries keep when their file is copied.
func checkNew(ctx context.Context, db *sql.DB, c cdb.Catalog) error {
	if c.SourceUri == nil {
		return nil
	}
	file, id, _ := strings.Cut(*c.SourceUri, "#")
	catalogs, err := cdb.New(db).ListCatalogs(ctx)
	if err != nil {
		return errors.Wrap(err, "import")
	}
	for _, old := range catalogs {
		if old.SourceUri == nil {
			continue
		}
		oldFile, oldID, _ := strings.Cut(*old.SourceUri, "#")
		if oldFile == file || old.Kind == c.Kind && id != "" && oldID == id {
			return errors.Newf("import: %s was %w into %s", sourceFile(c), ErrImported, libraryFile(ctx, db))
		}
	}
	return nil
}

func checkEmpty(ctx context.Context, db *sql.DB, c cdb.Catalog) error {
	var tracks bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tracks)").Scan(&tracks); err != nil {
		return errors.Wrap(err, "import")
	}
	if !tracks {
		return nil
	}
	return errors.Newf("import: %s %w from another source, which would be listed twice; import %s into a new library", libraryFile(ctx, db), ErrHasTracks, sourceFile(c))
}

func sourceFile(c cdb.Catalog) string {
	if c.SourceUri != nil {
		if file, err := convert.URIPath(*c.SourceUri); err == nil && file != "" {
			return filepath.FromSlash(file)
		}
	}
	return "the source"
}

func libraryFile(ctx context.Context, db *sql.DB) string {
	var file string
	if err := db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil || file == "" {
		return "this library"
	}
	return file
}
