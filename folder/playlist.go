package folder

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

const bom = "\ufeff"

var ErrPlaylistChanged = errors.New("folder: the playlist file was edited since its last import")

// ! An entry that doesn't resolve is empty, and names has its file name. One whose file isn't at the line's
// ! path, but was, is stale.
type list struct {
	entries  []string
	modified cdb.Time
	name     string
	names    []string
	rel      string
	stale    []bool
}

// ! A playlist is recognized by its file's path, and after its file moved by its time or entries. One
// ! whose file is gone stays.
func (im *importer) playlists(files []string) {
	var fresh []list
	for _, file := range files {
		l, err := im.list(file)
		if err != nil {
			im.skip(file, err)
			im.known.take(func(p cdb.CatalogPlaylist) bool { return *p.FilePath == l.rel })
			continue
		}
		fresh = append(fresh, l)
	}
	for _, same := range []func(cdb.CatalogPlaylist, list) bool{im.samePath, im.sameTime, im.sameEntries, im.sameName} {
		fresh = slices.DeleteFunc(fresh, func(l list) bool {
			p, ok := im.known.take(func(p cdb.CatalogPlaylist) bool { return same(p, l) })
			if ok {
				im.updatePlaylist(p, l)
			}
			return ok
		})
	}
	for _, l := range fresh {
		im.known.lastPosition++
		im.changes.Playlists++
		p := cdb.CatalogPlaylist{
			CatalogUuid: im.catalog.Uuid, FileModifiedAt: &l.modified, FilePath: &l.rel, Kind: "playlist", Name: l.name, Position: im.known.lastPosition, Uuid: cdb.NewUUID(),
		}
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, p)
		im.fill(p.Uuid, l.resolved())
	}
}

func (im *importer) samePath(p cdb.CatalogPlaylist, l list) bool { return *p.FilePath == l.rel }

func (im *importer) sameTime(p cdb.CatalogPlaylist, l list) bool {
	return p.FileModifiedAt != nil && p.FileModifiedAt.Equal(l.modified.Time) && im.shares(p, l)
}

func (im *importer) sameEntries(p cdb.CatalogPlaylist, l list) bool {
	old := im.known.entries[p.Uuid]
	return len(l.resolved()) > 0 && slices.Equal(im.named(l, old), old)
}

func (im *importer) sameName(p cdb.CatalogPlaylist, l list) bool {
	return playlistName(*p.FilePath) == l.name && im.shares(p, l)
}

func (im *importer) shares(p cdb.CatalogPlaylist, l list) bool {
	return slices.ContainsFunc(l.entries, func(e string) bool { return slices.Contains(im.known.entries[p.Uuid], e) })
}

func (k *known) take(match func(cdb.CatalogPlaylist) bool) (cdb.CatalogPlaylist, bool) {
	i := slices.IndexFunc(k.playlists, match)
	if i < 0 {
		return cdb.CatalogPlaylist{}, false
	}
	p := k.playlists[i]
	k.playlists = slices.Delete(k.playlists, i, i+1)
	return p, true
}

// ! The library owns the order until the file is edited, which replaces the entries with the file's.
func (im *importer) updatePlaylist(p cdb.CatalogPlaylist, l list) {
	old := im.known.entries[p.Uuid]
	entries, edited := im.arrived(l, old), p.FileModifiedAt == nil || !p.FileModifiedAt.Equal(l.modified.Time)
	if edited {
		entries = im.named(l, old)
	}
	moved, changed := *p.FilePath != l.rel, !slices.Equal(entries, old)
	if !edited && !moved && !changed {
		return
	}
	im.changes.Playlists++
	if p.Name == playlistName(*p.FilePath) {
		p.Name = l.name
	}
	p.FileModifiedAt, p.FilePath = &l.modified, &l.rel
	im.playlistRows = append(im.playlistRows, p)
	if !changed {
		return
	}
	im.refills[p.Uuid] = func(old []string) []string {
		if edited {
			return im.named(l, old)
		}
		return im.arrived(l, old)
	}
}

// ! A file new to the library, or moved to where a line expected it, takes the place of the missing one that
// ! had its path, or goes after the entry before it.
func (im *importer) arrived(l list, old []string) []string {
	out, at := slices.Clone(old), 0
	for i, e := range l.entries {
		if e == "" {
			continue
		}
		if !im.added[e] && (!im.relocated[e] || l.stale[i] || slices.Contains(old, e)) {
			if i := slices.Index(out[at:], e); i >= 0 {
				at += i + 1
			}
			continue
		}
		if i := slices.IndexFunc(out, func(o string) bool { return im.replaces(e, o) }); i >= 0 {
			out[i], at = e, i+1
			continue
		}
		out = slices.Insert(out, at, e)
		at++
	}
	return out
}

func (im *importer) replaces(arrived, old string) bool {
	i, ok := im.known.index[old]
	if !ok || im.known.claimed[i] {
		return false
	}
	if j, ok := im.known.index[arrived]; ok {
		return equal(im.known.rows[i].FilePath, im.known.rows[j].FilePath)
	}
	j := slices.IndexFunc(im.lib.CatalogTracks, func(ct cdb.CatalogTrack) bool { return ct.Uuid == arrived })
	return j >= 0 && equal(im.known.rows[i].FilePath, im.lib.CatalogTracks[j].FilePath)
}

// ! A line that doesn't resolve stands for the old entry with its name, as when a file moved to another
// ! folder.
func (im *importer) named(l list, old []string) []string {
	out, left := slices.Clone(l.entries), slices.Clone(old)
	for _, e := range l.resolved() {
		if at := slices.Index(left, e); at >= 0 {
			left = slices.Delete(left, at, at+1)
		}
	}
	for i, e := range out {
		if e != "" {
			continue
		}
		if at := slices.IndexFunc(left, func(o string) bool {
			return stem(l.names[i]) == stem(orEmpty(im.known.rows[im.known.index[o]].FileName))
		}); at >= 0 {
			out[i] = left[at]
			left = slices.Delete(left, at, at+1)
		}
	}
	return list{entries: out}.resolved()
}

func (l list) resolved() []string {
	return slices.DeleteFunc(slices.Clone(l.entries), func(e string) bool { return e == "" })
}

// ! A file's name without its extension and leading track number.
func stem(name string) string {
	name = strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	if s := strings.TrimLeft(name, "0123456789.-_ "); s != "" {
		return s
	}
	return name
}

func playlistName(rel string) string {
	name := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
	if dir := path.Base(path.Dir(rel)); name == "_"+dir {
		return dir
	}
	return name
}

func (im *importer) fill(playlist string, entries []string) {
	for i, uuid := range entries {
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, im.playlistTrack(playlist, uuid, i))
	}
}

func (im *importer) playlistTrack(playlist, track string, i int) cdb.CatalogPlaylistTrack {
	return cdb.CatalogPlaylistTrack{CatalogTrackUuid: track, CatalogUuid: im.catalog.Uuid, PlaylistUuid: playlist, Position: int64(i + 1)}
}

// ! The library can be reordered while files are read, so entries are read again before they are replaced.
func (im *importer) refill(ctx context.Context, tx *sql.Tx, playlist string, entries func(old []string) []string) error {
	q := cdb.New(tx)
	rows, err := q.ListPlaylistTracks(ctx, playlist)
	if err != nil {
		return err
	}
	var old []string
	for _, r := range rows {
		old = append(old, r.CatalogTrackUuid)
	}
	if err := q.DeletePlaylistTracks(ctx, playlist); err != nil {
		return err
	}
	for i, uuid := range entries(old) {
		if err := q.InsertCatalogPlaylistTrack(ctx, cdb.InsertCatalogPlaylistTrackParams(im.playlistTrack(playlist, uuid, i))); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) list(file string) (list, error) {
	rel, err := im.rel(file)
	l := list{name: playlistName(rel), rel: rel}
	if err != nil {
		return l, err
	}
	st, err := os.Stat(file)
	if err != nil {
		return l, err
	}
	l.modified = cdb.NewTime(st.ModTime())
	data, err := os.ReadFile(file)
	if err != nil {
		return l, err
	}
	lines := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte(bom))))
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if !isEntry(line) {
			continue
		}
		entry := entryFile(file, line)
		uuid, stale, err := im.entry(entry)
		if err != nil {
			im.skip(file, errors.Wrapf(err, "entry %q", line))
		}
		l.entries, l.names = append(l.entries, uuid), append(l.names, filepath.Base(entry))
		l.stale = append(l.stale, stale)
	}
	return l, lines.Err()
}

func isEntry(line string) bool { return line != "" && !strings.HasPrefix(line, "#") }

func entryFile(playlist, line string) string {
	entry := filepath.FromSlash(strings.TrimSpace(line))
	if !filepath.IsAbs(entry) {
		entry = filepath.Join(filepath.Dir(playlist), entry)
	}
	return filepath.Clean(entry)
}

// ! A playlist can spell a name in another case or Unicode normalization than the file system lists it.
func (im *importer) entry(file string) (uuid string, stale bool, err error) {
	if uuid, ok := im.present[file]; ok {
		return uuid, false, nil
	}
	want, err := os.Stat(file)
	if err != nil {
		if rel, relErr := im.rel(file); relErr == nil {
			if i, ok := im.known.paths[rel]; ok {
				return im.known.rows[i].Uuid, true, nil
			}
		}
		return "", false, err
	}
	if real, err := filepath.EvalSymlinks(file); err == nil && im.present[real] != "" {
		return im.present[real], false, nil
	}
	if im.infos == nil {
		im.infos = map[string]fs.FileInfo{}
		for name, uuid := range im.present {
			if st, err := os.Stat(name); err == nil {
				im.infos[uuid] = st
			}
		}
	}
	for uuid, st := range im.infos {
		if os.SameFile(want, st) {
			return uuid, false, nil
		}
	}
	return "", false, errors.New("not an imported audio file")
}

// ! WritePlaylist rewrites the file a playlist came from with the library's entries and order. The lines
// ! and comments of entries that stay are kept, as are lines for files the library doesn't have.
func WritePlaylist(ctx context.Context, db *sql.DB, uuid string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cdb.CheckWritable(ctx, tx); err != nil {
		return errors.Wrap(err, "folder")
	}
	q := cdb.New(tx)
	p, err := q.GetCatalogPlaylist(ctx, uuid)
	if err != nil {
		return errors.Wrapf(err, "folder: playlist %s", uuid)
	}
	// ! Writing first makes a library that is locked or read-only fail before the file changes.
	if err := q.UpsertCatalogPlaylist(ctx, cdb.UpsertCatalogPlaylistParams(p)); err != nil {
		return errors.Wrap(err, "folder")
	}
	if p.FilePath == nil {
		return errors.Newf("folder: playlist %q didn't come from a file", p.Name)
	}
	root, err := catalogRoot(ctx, q, p.CatalogUuid)
	if err != nil {
		return err
	}
	file := filepath.Join(root, filepath.FromSlash(*p.FilePath))
	st, err := os.Stat(file)
	if err != nil {
		return errors.Wrap(err, "folder")
	}
	if p.FileModifiedAt == nil || !p.FileModifiedAt.Equal(cdb.NewTime(st.ModTime()).Time) {
		return errors.Wrapf(ErrPlaylistChanged, "%s", file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return errors.Wrap(err, "folder")
	}
	entries, err := q.ListPlaylistTracks(ctx, uuid)
	if err != nil {
		return err
	}
	rows, err := q.ListCatalogTracks(ctx)
	if err != nil {
		return err
	}
	files := map[string]string{}
	for _, row := range rows {
		if row.CatalogUuid == p.CatalogUuid && row.FilePath != nil {
			files[row.Uuid] = filepath.Join(root, filepath.FromSlash(*row.FilePath))
		}
	}
	out, err := rewrite(file, string(data), entries, files)
	if err != nil {
		return err
	}
	if out == string(data) {
		return nil
	}
	modified, err := replaceFile(file, []byte(out), st.Mode())
	if err != nil {
		return errors.Wrap(err, "folder")
	}
	p.FileModifiedAt = &modified
	if err := q.UpsertCatalogPlaylist(ctx, cdb.UpsertCatalogPlaylistParams(p)); err != nil {
		return err
	}
	return tx.Commit()
}

func catalogRoot(ctx context.Context, q *cdb.Queries, uuid string) (string, error) {
	catalogs, err := q.ListCatalogs(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(catalogs, func(c cdb.Catalog) bool { return c.Uuid == uuid })
	if i < 0 || catalogs[i].Kind != CatalogKind || catalogs[i].SourceUri == nil {
		return "", errors.New("folder: the playlist's catalog isn't a folder")
	}
	u, err := url.Parse(*catalogs[i].SourceUri)
	if err != nil {
		return "", errors.Wrap(err, "folder")
	}
	return uriPath(u), nil
}

// ! A block is a playlist entry: the comments above it, its line, and after it any blocks for files the
// ! library doesn't have. An entry without a line gets its track's path.
type block struct {
	after    []string
	comments []string
	line     string
	track    string
}

func (b *block) lines() []string { return slices.Concat(b.comments, []string{b.line}, b.after) }

func rewrite(file, data string, entries []cdb.CatalogPlaylistTrack, files map[string]string) (string, error) {
	left := map[string]int{}
	for _, e := range entries {
		left[e.CatalogTrackUuid]++
	}
	tracks := map[string]string{}
	for uuid, name := range files {
		if at, ok := tracks[name]; !ok || left[uuid] > 0 && left[at] == 0 {
			tracks[name] = uuid
		}
	}
	head, blocks, tail := split(strings.TrimPrefix(data, bom))
	known := make([]bool, len(blocks))
	for i, b := range blocks {
		uuid := trackAt(entryFile(file, b.line), tracks)
		if known[i] = uuid != ""; left[uuid] > 0 {
			b.track = uuid
			left[uuid]--
		}
	}
	kept, last := map[string][]*block{}, &block{}
	for i, b := range blocks {
		if !known[i] {
			relocate(file, b, entries, files, left)
		}
		switch {
		case b.track != "":
			kept[b.track], last = append(kept[b.track], b), b
		case !known[i]:
			if last.track == "" {
				head = append(head, b.lines()...)
			} else {
				last.after = append(last.after, b.lines()...)
			}
		}
	}
	out := head
	for _, e := range entries {
		uuid := e.CatalogTrackUuid
		b := &block{}
		if len(kept[uuid]) > 0 {
			b, kept[uuid] = kept[uuid][0], kept[uuid][1:]
		}
		if b.line == "" {
			rel, err := filepath.Rel(filepath.Dir(file), files[uuid])
			if err != nil || files[uuid] == "" {
				return "", errors.Newf("folder: track %s has no path from %s", uuid, file)
			}
			b.line = filepath.ToSlash(rel)
			if !isEntry(b.line) || strings.TrimSpace(b.line) != b.line {
				b.line = "./" + b.line
			}
		}
		out = append(out, b.lines()...)
	}
	newline := "\n"
	if strings.Contains(data, "\r\n") {
		newline = "\r\n"
	}
	text := strings.Join(append(out, tail...), newline)
	if data == "" || strings.HasSuffix(data, "\n") {
		text += newline
	}
	if strings.HasPrefix(data, bom) {
		text = bom + text
	}
	return text, nil
}

// ! A line whose file is gone belongs to the entry of that name that has no line, whose file moved.
func relocate(file string, b *block, entries []cdb.CatalogPlaylistTrack, files map[string]string, left map[string]int) {
	name := stem(filepath.Base(entryFile(file, b.line)))
	i := slices.IndexFunc(entries, func(e cdb.CatalogPlaylistTrack) bool {
		return left[e.CatalogTrackUuid] > 0 && stem(filepath.Base(files[e.CatalogTrackUuid])) == name
	})
	if i >= 0 {
		b.line, b.track = "", entries[i].CatalogTrackUuid
		left[b.track]--
	}
}

func split(text string) (head []string, blocks []*block, tail []string) {
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		entry := strings.TrimSpace(line)
		switch {
		case isEntry(entry):
			blocks, tail = append(blocks, &block{comments: tail, line: line}), nil
		case len(blocks) == 0 && len(tail) == 0 && !aboutTrack(entry):
			head = append(head, line)
		default:
			tail = append(tail, line)
		}
	}
	return head, blocks, tail
}

func aboutTrack(comment string) bool {
	return strings.HasPrefix(comment, "#EXT") && !slices.ContainsFunc([]string{"#EXTENC", "#EXTM3U"}, func(d string) bool { return strings.HasPrefix(comment, d) })
}

func trackAt(file string, tracks map[string]string) string {
	if uuid, ok := tracks[file]; ok {
		return uuid
	}
	want, err := os.Stat(file)
	if err != nil {
		return ""
	}
	for name, uuid := range tracks {
		if st, err := os.Stat(name); err == nil && os.SameFile(want, st) {
			return uuid
		}
	}
	return ""
}

func replaceFile(file string, data []byte, mode fs.FileMode) (cdb.Time, error) {
	f, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+"-*")
	if err != nil {
		return cdb.Time{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Chmod(mode.Perm()), f.Sync(), f.Close()); err != nil {
		return cdb.Time{}, err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return cdb.Time{}, err
	}
	st, err := os.Stat(file)
	if err != nil {
		return cdb.Time{}, err
	}
	return cdb.NewTime(st.ModTime()), nil
}
