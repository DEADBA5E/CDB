package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/itunes"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/DEADBA5E/CDB/pdb"
	"github.com/DEADBA5E/CDB/source"
	"github.com/DEADBA5E/CDB/traktor"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

// ! An origin is a library of other software that SRC names. what is how a person calls it, and keep says where the
// ! new library must be for its track paths to lead to files.
type origin struct {
	drive  bool
	keep   string
	source importer.Source
	what   string
}

// ! originOf is nil for music.
func originOf(src, out string, maps []traktor.Map) (*origin, error) {
	switch strings.ToLower(filepath.Ext(src)) {
	case ".nml":
		library, err := filepath.Abs(out)
		if err != nil {
			return nil, err
		}
		return &origin{
			keep:   "keep the library in the folder the collection was imported into",
			source: traktor.Source{File: src, Options: traktor.Options{Maps: maps, Root: filepath.Dir(library)}},
			what:   "a .nml collection",
		}, nil
	case ".xml":
		return &origin{keep: "keep the library in the iTunes folder or next to a link to its media folder", source: itunes.Source{File: src}, what: "an XML export"}, nil
	}
	s, err := driveSource(src)
	if s == nil || err != nil {
		return nil, err
	}
	return &origin{drive: isFolder(src), keep: "keep the library in the top folder of the drive", source: s, what: "a rekordbox drive"}, nil
}

// ! driveSource takes a drive or one of its databases. A drive with both is read from its OneLibrary, which has more.
func driveSource(src string) (importer.Source, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	for _, db := range []struct {
		open func(root string) importer.Source
		path string
	}{
		{open: func(root string) importer.Source { return onelib.Source{Root: root} }, path: onelib.LibraryPath},
		{open: func(root string) importer.Source { return pdb.Source{Root: root} }, path: pdb.Path},
	} {
		path := filepath.FromSlash(db.path)
		if at := len(abs) - len(path); at > 0 && os.IsPathSeparator(abs[at-1]) && strings.EqualFold(abs[at:], path) {
			return db.open(abs[:at]), nil
		}
		if st, err := os.Stat(filepath.Join(abs, path)); err == nil && st.Mode().IsRegular() {
			return db.open(abs), nil
		}
	}
	return nil, nil
}

// ! needsOut refuses an origin without -o, except a drive that has a library of its music folder, which is then what to
// ! bring up to date.
func needsOut(ctx context.Context, o *origin, src string) error {
	if o.drive {
		found, err := source.Resolve(ctx, []string{src})
		if err != nil {
			return err
		}
		if music, err := ofFolders(ctx, found[0].Library); music || err != nil {
			return err
		}
	}
	return cli.UsageError("import: %s needs -o LIBRARY.cdb", o.what)
}

// ! ofFolders reports whether a library was made from music folders, so that a drive is one more of them or the same.
func ofFolders(ctx context.Context, library string) (bool, error) {
	if _, err := os.Stat(library); err != nil {
		return false, nil
	}
	db, err := cdb.OpenQuick(ctx, library)
	if err != nil {
		return false, err
	}
	catalogs, err := cdb.New(db).ListCatalogs(ctx)
	return slices.ContainsFunc(catalogs, func(c cdb.Catalog) bool { return c.Kind == folder.CatalogKind }), errors.CombineErrors(err, db.Close())
}

func isFolder(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func report(w io.Writer, r importer.Report, list bool) {
	line := func(what string, groups importer.Groups) {
		if len(groups) == 0 {
			return
		}
		counts := make([]string, len(groups))
		for i, g := range groups {
			counts[i] = g.String()
		}
		fmt.Fprintf(w, "  %s %s\n", what, strings.Join(counts, ", "))
	}
	line("imported without a file:", r.NoFile)
	line("skipped", r.Skipped)
	if r.Damaged > 0 {
		line("left out or repaired", importer.Groups{{Items: make([]string, r.Damaged), Many: "damaged values", One: "damaged value"}})
	}
	line("selected analyses:", r.Analyses)
	if !list {
		return
	}
	for _, groups := range []importer.Groups{r.NoFile, r.Skipped, r.Analyses} {
		for _, g := range groups {
			fmt.Fprintf(w, "  %s:\n    %s\n", g.Many, strings.Join(g.Items, "\n    "))
		}
	}
}
