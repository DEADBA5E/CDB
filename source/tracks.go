package source

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	cdb "github.com/DEADBA5E/CDB/v2"

	"github.com/DEADBA5E/CDB/folder"
)

// ! Asked reports whether a track with this path under the root was asked for.
func (s Source) Asked(rel string) bool {
	return len(s.Scopes) == 0 || slices.ContainsFunc(s.Scopes, func(scope string) bool {
		return scope == "" || rel == scope || strings.HasPrefix(rel, scope+"/")
	})
}

// ! Audio finds the file of a track that a library has these rows for, and its path under the root as the row that led
// ! to it has it. The library's own folder comes first, because the address saved with a track is out of date once the
// ! folder was moved. When the file is gone, the path is that of the first row.
func (s Source) Audio(t cdb.Track, rows []cdb.CatalogTrack) (file, rel string, info fs.FileInfo, ok bool) {
	type place struct{ file, rel string }
	var found []place
	for _, r := range rows {
		if r.FilePath != nil && r.FileUri != nil {
			found = append(found, place{file: filepath.Join(s.Root, filepath.FromSlash(*r.FilePath)), rel: *r.FilePath})
		}
	}
	for _, r := range rows {
		if r.FileUri == nil || !strings.HasPrefix(*r.FileUri, "file:") {
			continue
		}
		if p, err := folder.URIPath(*r.FileUri); err == nil {
			at := place{file: p}
			if r.FilePath != nil {
				at.rel = *r.FilePath
			}
			found = append(found, at)
		}
	}
	if t.FilePath != nil {
		found = append(found, place{file: filepath.Join(s.Root, filepath.FromSlash(*t.FilePath)), rel: *t.FilePath})
		if filepath.IsAbs(*t.FilePath) {
			found = append(found, place{file: *t.FilePath, rel: *t.FilePath})
		}
	}
	for _, p := range found {
		if st, err := os.Stat(p.file); err == nil && st.Mode().IsRegular() {
			return p.file, cmp.Or(p.rel, filepath.Base(p.file)), st, true
		}
		rel = cmp.Or(rel, p.rel)
	}
	return "", cmp.Or(rel, t.Uuid), nil, false
}

// ! Used leaves out the playlists and folders that have nothing in them, given how many tracks each playlist has.
func Used(lists []cdb.CatalogPlaylist, size map[string]int64) []cdb.CatalogPlaylist {
	parents := map[string]*string{}
	for _, p := range lists {
		parents[p.Uuid] = p.ParentUuid
	}
	keep := map[string]bool{}
	for _, p := range lists {
		if size[p.Uuid] == 0 {
			continue
		}
		for at := &p.Uuid; at != nil && !keep[*at]; at = parents[*at] {
			keep[*at] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(lists), func(p cdb.CatalogPlaylist) bool { return !keep[p.Uuid] })
}
