package source

import (
	"cmp"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	format "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
	v1 "github.com/DEADBA5E/CDB/v1"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

const (
	DefaultLibrary = "main.cdb"
	Ext            = ".cdb"
)

type severalFolders struct {
	library string
	roots   []string
}

func (e *severalFolders) Error() string {
	return e.library + ": imported from several folders; each needs its own library"
}

func (e *severalFolders) covers(file string) bool {
	return slices.ContainsFunc(e.roots, func(root string) bool {
		_, ok := below(root, file)
		return ok
	})
}

// ! A Source is a library that a command's arguments name. Music is the folder or audio file that Sync
// ! brings it up to date with, if any. Root is what its track paths are relative to, and Scopes are the
// ! paths under it that were asked for, where an empty one means all of it.
type Source struct {
	Exists  bool
	Library string
	Music   string
	Root    string
	Scopes  []string
}

// ! OrCurrent is the current folder when no arguments were given.
func OrCurrent(args []string) []string {
	if len(args) == 0 {
		return []string{"."}
	}
	return args
}

func IsLibrary(file string) bool { return strings.EqualFold(filepath.Ext(file), Ext) }

// ! Resolve finds the library that each folder, audio file, .cdb library or sidecar belongs to: the one
// ! in a folder or in a folder above that covers it, or else the new one to make for it.
func Resolve(ctx context.Context, args []string) ([]Source, error) {
	var out []Source
	for _, src := range OrCurrent(args) {
		t, err := resolveOne(ctx, src)
		if err != nil {
			return nil, err
		}
		if !t.Exists {
			if i := slices.IndexFunc(out, func(o Source) bool { return o.makes(t.Music) }); i >= 0 {
				rel, _ := below(out[i].Root, t.Music)
				out[i].Scopes = append(out[i].Scopes, rel)
				continue
			}
			out = slices.DeleteFunc(out, func(o Source) bool { return !o.Exists && t.makes(o.Music) })
		}
		if i := slices.IndexFunc(out, func(o Source) bool { return o.Library == t.Library }); i >= 0 {
			out[i].Scopes = append(out[i].Scopes, t.Scopes...)
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// ! makes reports whether a new folder library will hold a file or folder.
func (t Source) makes(music string) bool {
	_, ok := below(t.Music, music)
	return ok && !t.Exists && t.Music == t.Root
}

func resolveOne(ctx context.Context, src string) (Source, error) {
	abs, err := onDisk(src)
	if err != nil {
		return Source{}, errors.Wrap(err, "source")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return Source{}, errors.Wrap(err, "source")
	}
	switch {
	case st.IsDir():
		return resolveFolder(ctx, abs)
	case IsLibrary(abs):
		return resolveLibrary(ctx, abs)
	case folder.IsAudio(abs):
		if t, ok, err := covering(ctx, abs); ok || err != nil {
			return t, err
		}
		_, err := os.Stat(abs + Ext)
		return Source{Exists: err == nil, Library: abs + Ext, Music: abs, Root: filepath.Dir(abs), Scopes: []string{""}}, nil
	}
	return Source{}, errors.Newf("%s is not a folder, an audio file or a .cdb", src)
}

func resolveLibrary(ctx context.Context, file string) (Source, error) {
	t := Source{Exists: true, Library: file, Root: filepath.Dir(file), Scopes: []string{""}}
	if audio := strings.TrimSuffix(file, filepath.Ext(file)); folder.IsAudio(audio) {
		if _, err := os.Stat(audio); err == nil {
			t.Music = audio
		}
		return t, nil
	}
	root, unused, err := musicFolder(ctx, file)
	if unused {
		root = t.Root
	}
	if root != "" {
		t.Root, t.Music = root, root
	}
	return t, err
}

func resolveFolder(ctx context.Context, dir string) (Source, error) {
	libs, err := libraries(dir)
	if err != nil {
		return Source{}, err
	}
	switch len(libs) {
	case 0:
		if t, ok, err := covering(ctx, dir); ok || err != nil {
			return t, err
		}
		if link, err := linked(dir); link != "" || err != nil {
			return Source{}, cmp.Or(err, errors.Newf("%s is a symlink; give the .cdb it points to", link))
		}
		return Source{Library: filepath.Join(dir, DefaultLibrary), Music: dir, Root: dir, Scopes: []string{""}}, nil
	case 1:
		t, err := resolveLibrary(ctx, libs[0])
		if err != nil {
			return Source{}, err
		}
		if t.Music == "" {
			return t, nil
		}
		rel, ok := below(t.Root, dir)
		if !ok {
			return Source{}, errors.Newf("%s was imported from %s, not from this folder; give the .cdb itself", libs[0], t.Root)
		}
		t.Scopes = []string{rel}
		return t, nil
	}
	return Source{}, severalLibraries(dir, libs)
}

func severalLibraries(dir string, libs []string) error {
	return errors.Newf("%s has several libraries (%s); give one of them", dir, strings.Join(libs, ", "))
}

// ! covering finds the nearest library in a folder above file that was imported from a folder holding it.
func covering(ctx context.Context, file string) (Source, bool, error) {
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		libs, err := libraries(dir)
		if err != nil && !errors.Is(err, fs.ErrPermission) {
			return Source{}, false, err
		}
		var found []Source
		for _, lib := range libs {
			root, _, err := musicFolder(ctx, lib)
			var several *severalFolders
			if errors.As(err, &several) && several.covers(file) {
				return Source{}, false, err
			}
			if unavailable(ctx, err) {
				return Source{}, false, err
			}
			if err != nil || root == "" {
				continue
			}
			if rel, ok := below(root, file); ok {
				found = append(found, Source{Exists: true, Library: lib, Music: root, Root: root, Scopes: []string{rel}})
			}
		}
		if len(found) > 1 {
			return Source{}, false, severalLibraries(dir, libs)
		}
		if len(found) == 1 {
			return found[0], true, nil
		}
		if dir == filepath.Dir(dir) {
			return Source{}, false, nil
		}
	}
}

// ! A library that can't be read now may be the one that covers a file, unlike one that isn't a CDB file
// ! of this version.
func unavailable(ctx context.Context, err error) bool {
	const busy, locked, ioError, cannotOpen = 5, 6, 10, 14
	var sqlite interface{ Code() int }
	return err != nil && ctx.Err() != nil ||
		errors.As(err, &sqlite) && slices.Contains([]int{busy, locked, ioError, cannotOpen}, sqlite.Code()&0xff)
}

// ! musicFolder is the folder a library was imported from, or the library's own folder when both were
// ! moved. It is empty for a library that wasn't imported from a folder, which is
// ! unused if nothing at all was imported into it, or only an empty folder that is gone.
func musicFolder(ctx context.Context, lib string) (root string, unused bool, err error) {
	db, err := openEither(ctx, lib, v1.OpenQuick, cdb.OpenQuick)
	if err != nil {
		return "", false, errors.Wrapf(err, "%s", lib)
	}
	defer db.Close()
	q := cdb.New(db)
	catalogs, err := q.ListCatalogs(ctx)
	if err != nil {
		return "", false, errors.Wrapf(err, "%s", lib)
	}
	unused = !slices.ContainsFunc(catalogs, func(c cdb.Catalog) bool { return c.Kind != "main" })
	catalogs = slices.DeleteFunc(catalogs, func(c cdb.Catalog) bool { return c.Kind != folder.CatalogKind || c.SourceUri == nil })
	if len(catalogs) == 0 {
		return "", unused, nil
	}
	var roots []string
	for _, c := range catalogs {
		if root, err = folder.URIPath(*c.SourceUri); err != nil {
			return "", false, errors.Wrapf(err, "%s", lib)
		}
		roots = append(roots, root)
	}
	if len(roots) > 1 {
		return "", false, &severalFolders{library: lib, roots: roots}
	}
	if _, err := os.Stat(root); err == nil {
		return root, false, nil
	}
	rows, err := q.ListCatalogTracks(ctx)
	if err != nil {
		return "", false, errors.Wrapf(err, "%s", lib)
	}
	if !slices.ContainsFunc(rows, func(r cdb.CatalogTrack) bool { return r.CatalogUuid == catalogs[0].Uuid }) {
		return "", true, nil
	}
	if folder.Holds(filepath.Dir(lib), catalogs[0].Uuid, rows) {
		return filepath.Dir(lib), false, nil
	}
	return "", false, errors.Newf("the music folder of %s is not there: %s", lib, root)
}

func below(root, file string) (string, bool) {
	if resolved, err := onDisk(root); err == nil {
		root = resolved
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	return filepath.ToSlash(rel), true
}

// ! onDisk is the absolute path without symlinks and spelled as the folders list it, since the file system
// ! may ignore case and accent encoding but the paths in a library don't.
func onDisk(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	return spelled(abs)
}

func spelled(path string) (string, error) {
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	parent, err := spelled(parent)
	if err != nil {
		return "", err
	}
	typed := filepath.Join(parent, filepath.Base(path))
	st, err := os.Lstat(typed)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return typed, nil
	}
	if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == filepath.Base(path) }) {
		return typed, nil
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && os.SameFile(st, info) {
			return filepath.Join(parent, e.Name()), nil
		}
	}
	return typed, nil
}

func libraries(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errors.Wrap(err, "source")
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && namesLibrary(e.Name()) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

func namesLibrary(name string) bool {
	return IsLibrary(name) && !strings.HasPrefix(name, ".") && !folder.IsAudio(strings.TrimSuffix(name, filepath.Ext(name)))
}

// ! linked is a symlink to a library in a folder. The library may belong to the folder it is really in, so it
// ! isn't used, but the folder doesn't get a second one either.
func linked(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", errors.Wrap(err, "source")
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 && namesLibrary(e.Name()) {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	return "", nil
}

// ! Open opens the library to read and write, or one of version 1 only to read, with the tables and columns
// ! of version 2.
func (t Source) Open(ctx context.Context) (*sql.DB, error) {
	if !t.Exists {
		return nil, errors.Newf("%s has no library yet; import or analyze it first", cmp.Or(t.Music, t.Root))
	}
	return openEither(ctx, t.Library, v1.Open, cdb.Open)
}

type opener func(context.Context, string) (*sql.DB, error)

// ! openEither leaves a file whose version can't be read to version 2, which can repair one that an
// ! interrupted write left behind.
func openEither(ctx context.Context, library string, one, two opener) (*sql.DB, error) {
	if version, err := format.FileVersion(ctx, library); err == nil && version.Major == v1.Major {
		return one(ctx, library)
	}
	return two(ctx, library)
}

// ! Sync opens a library, making it if needed, and brings it up to date with its music. One without Music
// ! is only opened.
func (t Source) Sync(ctx context.Context) (*sql.DB, folder.Changes, error) {
	db, err := cdb.Open(ctx, t.Library)
	if err != nil || t.Music == "" {
		return db, folder.Changes{}, err
	}
	changes, err := folder.Sync(ctx, db, t.Music)
	if err != nil {
		return nil, changes, errors.CombineErrors(err, db.Close())
	}
	return db, changes, nil
}
