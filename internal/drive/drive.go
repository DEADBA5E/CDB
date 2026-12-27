// ! Package drive has what the two databases of a rekordbox drive share when they are imported.
package drive

import (
	"os"
	"path/filepath"

	"github.com/DEADBA5E/CDB/internal/convert"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

// ! Locate records which database on which drive a library was read from, and where its files are.
func Locate(lib *cdb.Library, root, database, kind string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return errors.Wrap(err, kind)
	}
	file := filepath.Join(abs, filepath.FromSlash(database))
	st, err := os.Stat(file)
	if err != nil {
		return errors.Wrap(err, kind)
	}
	c := &lib.Catalogs[0]
	name := convert.OrEmpty(c.Name)
	if name == "" {
		name = filepath.Base(abs)
	}
	uuid := c.Uuid
	*c = convert.NewCatalog(kind, name)
	c.SourceUri, c.Uuid = new(convert.FileURI(file, "")), uuid
	observed := convert.Timestamp(st.ModTime())
	for i := range lib.CatalogTracks {
		ct := &lib.CatalogTracks[i]
		ct.ObservedAt = observed
		if ct.FilePath != nil {
			ct.FileUri = new(convert.FileURI(filepath.Join(abs, filepath.FromSlash(*ct.FilePath)), ""))
		}
	}
	return nil
}
