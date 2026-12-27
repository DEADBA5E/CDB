package folder

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/internal/convert"
)

const FileCatalogKind = "file"

type Changes struct {
	Added     int
	Catalog   cdb.Catalog
	Changed   int
	Missing   int
	Moved     int
	Playlists int
	Skipped   []error
	Unchanged int
}

func (c Changes) Any() bool { return c.Added+c.Changed+c.Missing+c.Moved+c.Playlists > 0 }

// ! Sync brings a library up to date with a folder, or with one audio file. Analyses, edited metadata and
// ! playlists of other catalogs stay. A file that is gone keeps its track and its catalog_tracks row, whose
// ! file_uri becomes NULL, and is recognized when it returns. An unreadable file or playlist entry is
// ! reported in Changes.Skipped.
func Sync(ctx context.Context, db *sql.DB, file string) (Changes, error) {
	if err := cdb.CheckWritable(ctx, db); err != nil {
		return Changes{}, errors.Wrap(err, "folder")
	}
	abs, err := resolve(file)
	if err != nil {
		return Changes{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return Changes{}, errors.Wrap(err, "folder")
	}
	im := newImporter(abs, newCatalog(CatalogKind, abs))
	var audio, playlists []string
	switch {
	case st.IsDir():
		if audio, playlists, err = im.walk(ctx); err != nil {
			return Changes{}, err
		}
	case IsAudio(abs):
		im, audio = newImporter(filepath.Dir(abs), newCatalog(FileCatalogKind, abs)), []string{abs}
	default:
		return Changes{}, errors.Newf("folder: %s is neither a folder nor an audio file", file)
	}
	if err := im.load(ctx, db); err != nil {
		return Changes{}, errors.Wrap(err, "folder")
	}
	if err := im.scan(ctx, audio, playlists); err != nil {
		return Changes{}, err
	}
	im.miss()
	im.repoint()
	im.changes.Catalog = im.catalog
	return im.changes, errors.Wrap(im.save(ctx, db), "folder")
}

func (im *importer) skip(file string, err error) {
	im.changes.Skipped = append(im.changes.Skipped, errors.Wrapf(err, "folder: %s", file))
}

type known struct {
	albums       map[string]cdb.Album
	artists      map[string]string
	before       map[string]cdb.CatalogTrack
	claimed      map[int]bool
	dirtyRows    map[int]bool
	edits        map[string][]func(cdb.Track) cdb.Track
	entries      map[string][]string
	exists       bool
	index        map[string]int
	lastPosition int64
	paths        map[string]int
	playlists    []cdb.CatalogPlaylist
	rows         []cdb.CatalogTrack
	trackPaths   map[string]cdb.Track
	tracks       map[string]cdb.Track
	was          map[string]cdb.CatalogTrack
}

func newKnown() known {
	return known{
		albums: map[string]cdb.Album{}, artists: map[string]string{}, before: map[string]cdb.CatalogTrack{}, claimed: map[int]bool{}, dirtyRows: map[int]bool{}, edits: map[string][]func(cdb.Track) cdb.Track{},
		entries: map[string][]string{}, index: map[string]int{}, paths: map[string]int{}, trackPaths: map[string]cdb.Track{}, tracks: map[string]cdb.Track{}, was: map[string]cdb.CatalogTrack{},
	}
}

func (k *known) edit(track string, f func(cdb.Track) cdb.Track) {
	k.tracks[track] = f(k.tracks[track])
	k.edits[track] = append(k.edits[track], f)
}

func (im *importer) load(ctx context.Context, db *sql.DB) error {
	q := cdb.New(db)
	catalogs, err := q.ListCatalogs(ctx)
	if err != nil {
		return err
	}
	rows, err := q.ListCatalogTracks(ctx)
	if err != nil {
		return err
	}
	if c, ok := im.adopt(catalogs, rows); ok {
		c.Name, c.SourceUri, c.UpdatedAt = im.catalog.Name, im.catalog.SourceUri, im.catalog.UpdatedAt
		im.catalog, im.known.exists = c, true
	} else {
		im.lib.Catalogs = []cdb.Catalog{im.catalog}
	}
	listed := map[string]bool{}
	for _, r := range rows {
		if r.Provider == Provider {
			listed[r.TrackUuid] = true
		}
		if r.CatalogUuid != im.catalog.Uuid {
			continue
		}
		i := len(im.known.rows)
		im.known.index[r.Uuid] = i
		im.known.rows = append(im.known.rows, r)
		if r.FilePath != nil {
			im.known.was[r.TrackUuid+*r.FilePath] = r
			im.known.before[r.Uuid] = r
			im.known.claimed[i] = im.closed(*r.FilePath)
			if at, ok := im.known.paths[*r.FilePath]; !ok || im.known.rows[at].FileUri == nil {
				im.known.paths[*r.FilePath] = i
			}
		}
		if source(r) != "" {
			im.tracks[identity(r)] = r.TrackUuid
		}
	}
	tracks, err := q.ListTracks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tracks {
		im.known.tracks[t.Uuid] = t
		if t.FilePath != nil && !listed[t.Uuid] {
			im.known.trackPaths[*t.FilePath] = t
		}
	}
	artists, err := q.ListArtists(ctx)
	if err != nil {
		return err
	}
	for _, a := range artists {
		if a.Name != nil {
			im.known.artists[a.Uuid] = *a.Name
			im.artists[*a.Name] = a.Uuid
		}
	}
	albums, err := q.ListAlbums(ctx)
	if err != nil {
		return err
	}
	for _, a := range albums {
		im.known.albums[a.Uuid] = a
		if a.Name != nil && a.ArtistUuid != nil {
			im.albums[*a.ArtistUuid+"\x00"+*a.Name] = a.Uuid
		}
	}
	for _, r := range im.known.rows {
		if t := im.known.tracks[r.TrackUuid]; r.FilePath != nil && t.AlbumUuid != nil {
			if a := im.known.albums[*t.AlbumUuid]; a.Name != nil && a.ArtistUuid == nil {
				im.albums[filepath.ToSlash(filepath.Dir(*r.FilePath))+"\x00"+*a.Name] = a.Uuid
			}
		}
	}
	playlists, err := q.ListCatalogPlaylists(ctx)
	if err != nil {
		return err
	}
	for _, p := range playlists {
		if p.CatalogUuid != im.catalog.Uuid {
			continue
		}
		im.known.lastPosition = max(im.known.lastPosition, p.Position)
		if p.FilePath != nil && !im.closed(*p.FilePath) {
			im.known.playlists = append(im.known.playlists, p)
		}
	}
	entries, err := q.ListCatalogPlaylistTracks(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(entries, func(a, b cdb.CatalogPlaylistTrack) int { return int(a.Position - b.Position) })
	for _, e := range entries {
		if e.CatalogUuid == im.catalog.Uuid {
			im.known.entries[e.PlaylistUuid] = append(im.known.entries[e.PlaylistUuid], e.CatalogTrackUuid)
		}
	}
	return nil
}

func (im *importer) closed(rel string) bool {
	return slices.ContainsFunc(im.unreadable, func(dir string) bool { return strings.HasPrefix(rel, dir+"/") })
}

// ! A catalog is the same one when its source is this folder, even through a symlink or in another
// ! spelling. One whose source is gone or can't be read is taken over when most of its files are in the new one, as when the
// ! music moved to another mount point, or when it is empty and no other one fits.
func (im *importer) adopt(catalogs []cdb.Catalog, rows []cdb.CatalogTrack) (cdb.Catalog, bool) {
	want := im.catalog
	catalogs = slices.DeleteFunc(slices.Clone(catalogs), func(c cdb.Catalog) bool { return c.Kind != want.Kind || c.SourceUri == nil })
	if i := slices.IndexFunc(catalogs, func(c cdb.Catalog) bool { return *c.SourceUri == *want.SourceUri }); i >= 0 {
		return catalogs[i], true
	}
	here, err := statURI(*want.SourceUri)
	if err != nil {
		return cdb.Catalog{}, false
	}
	var empty, gone []cdb.Catalog
	for _, c := range catalogs {
		there, err := statURI(*c.SourceUri)
		switch {
		case err == nil && os.SameFile(here, there):
			return c, true
		case err == nil || !im.holds(c.Uuid, rows):
		case slices.ContainsFunc(rows, func(r cdb.CatalogTrack) bool { return r.CatalogUuid == c.Uuid }):
			gone = append(gone, c)
		default:
			empty = append(empty, c)
		}
	}
	if len(gone) == 0 {
		gone = empty
	}
	if len(gone) != 1 {
		return cdb.Catalog{}, false
	}
	return gone[0], true
}

func statURI(uri string) (os.FileInfo, error) {
	p, err := URIPath(uri)
	if err != nil {
		return nil, err
	}
	return os.Stat(p)
}

func (im *importer) holds(catalog string, rows []cdb.CatalogTrack) bool {
	if im.catalog.Kind == FileCatalogKind {
		file, err := URIPath(*im.catalog.SourceUri)
		if err != nil {
			return false
		}
		ct, _, err := im.read(file)
		return err == nil && slices.ContainsFunc(rows, func(r cdb.CatalogTrack) bool {
			return r.CatalogUuid == catalog && (sameFile(r, ct) || sameSong(r, ct))
		})
	}
	return Holds(im.root, catalog, rows)
}

// ! Holds reports whether a folder has most of the files a catalog last saw, as when its music was moved
// ! there. A catalog without tracks fits any folder.
func Holds(dir, catalog string, rows []cdb.CatalogTrack) bool {
	var all, here, listed int
	for _, r := range rows {
		if r.CatalogUuid == catalog {
			listed++
		}
		if r.CatalogUuid != catalog || r.FileUri == nil || r.FilePath == nil || r.FileSize == nil {
			continue
		}
		all++
		if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(*r.FilePath))); err == nil && st.Size() == *r.FileSize {
			here++
		}
	}
	return here*2 > all || listed == 0
}

type found struct {
	art  *cdb.ArtworkFile
	file string
	row  cdb.CatalogTrack
}

func (im *importer) scan(ctx context.Context, audio, playlists []string) error {
	var fresh []found
	for _, p := range audio {
		if err := ctx.Err(); err != nil {
			return err
		}
		same, err := im.unchanged(p)
		if err != nil {
			im.skip(p, err)
			if !errors.Is(err, os.ErrNotExist) {
				im.keep(p)
			}
			continue
		}
		if same {
			continue
		}
		row, pictures, err := im.read(p)
		if err != nil {
			im.skip(p, err)
			im.keep(p)
			continue
		}
		fresh = append(fresh, found{art: im.cover(pictures), file: p, row: row})
	}
	for _, match := range []func(cdb.CatalogTrack) int{im.sameTrack, im.moved, im.reissued, im.retagged} {
		fresh = slices.DeleteFunc(fresh, func(f found) bool {
			i := match(f.row)
			if i < 0 {
				return false
			}
			im.update(i, f)
			return true
		})
	}
	for _, f := range fresh {
		im.add(f)
	}
	im.playlists(playlists)
	return nil
}

func (im *importer) keep(file string) {
	if rel, err := im.rel(file); err == nil {
		if i, ok := im.known.paths[rel]; ok {
			im.known.claimed[i] = true
			im.present[file] = im.known.rows[i].Uuid
		}
	}
}

func (im *importer) unchanged(file string) (bool, error) {
	st, err := os.Stat(file)
	if err != nil {
		return false, err
	}
	rel, err := im.rel(file)
	if err != nil {
		return false, err
	}
	i, ok := im.known.paths[rel]
	if !ok {
		return false, nil
	}
	r := &im.known.rows[i]
	if r.FileSize == nil || *r.FileSize != st.Size() || r.AddedAt == nil || !r.AddedAt.Equal(cdb.NewTime(st.ModTime()).Time) {
		return false, nil
	}
	if r.AudioFingerprint == nil {
		if r.AudioFingerprint, err = fingerprint(file); err != nil {
			return false, err
		}
		if r.AudioFingerprint != nil {
			im.known.dirtyRows[i] = true
		}
	}
	im.known.claimed[i] = true
	im.present[file] = r.Uuid
	switch {
	case r.FileUri == nil:
		im.changes.Added++
	case *r.FileUri != convert.FileURI(file, ""):
		im.changes.Moved++
	default:
		im.changes.Unchanged++
		return true, nil
	}
	r.FileUri = new(convert.FileURI(file, ""))
	im.known.dirtyRows[i] = true
	return true, nil
}

func (im *importer) atPath(ct cdb.CatalogTrack) (int, bool) {
	i, ok := im.known.paths[*ct.FilePath]
	return i, ok && !im.known.claimed[i]
}

func (im *importer) sameTrack(ct cdb.CatalogTrack) int {
	if i, ok := im.atPath(ct); ok && identity(im.known.rows[i]) == identity(ct) {
		return i
	}
	return -1
}

// ! Different songs can share a size and time, such as stems from one archive, and then only their tags
// ! tell them apart.
func (im *importer) moved(ct cdb.CatalogTrack) int {
	songs := map[string]bool{}
	for _, r := range im.known.before {
		if sameFile(r, ct) {
			songs[identity(r)] = true
		}
	}
	if len(songs) > 1 {
		return -1
	}
	return im.find(func(r cdb.CatalogTrack) bool { return sameFile(r, ct) })
}

func (im *importer) reissued(ct cdb.CatalogTrack) int {
	return im.find(func(r cdb.CatalogTrack) bool { return sameSong(r, ct) })
}

// ! A file whose tags changed keeps its track; another song that took the path gets its own.
func (im *importer) retagged(ct cdb.CatalogTrack) int {
	i, ok := im.atPath(ct)
	if !ok {
		return -1
	}
	r := im.known.rows[i]
	from, to := source(r), source(ct)
	isrcs, title, duration := r.Isrc != nil && ct.Isrc != nil, fold(r.Title) == fold(ct.Title), common(r.Duration, ct.Duration)
	switch {
	case isrcs && fold(r.Isrc) == fold(ct.Isrc), from != "" && from == to && !im.generic(from):
		ok = true
	case isrcs, from != "" && to != "" && from != to:
		ok = title && duration
	default:
		ok = title || from == to && duration
	}
	if !ok {
		return -1
	}
	return i
}

// ! A generic URL, such as an album's or a shop's, is in the tags of several songs.
func (im *importer) generic(url string) bool {
	songs := map[string]bool{}
	for _, r := range im.known.rows {
		if source(r) == url {
			songs[identity(r)] = true
		}
	}
	return len(songs) > 1
}

func (im *importer) find(match func(cdb.CatalogTrack) bool) int {
	for i, r := range im.known.rows {
		if !im.known.claimed[i] && match(r) {
			return i
		}
	}
	return -1
}

func sameFile(a, b cdb.CatalogTrack) bool {
	return equal(a.FileSize, b.FileSize) && equal(a.Duration, b.Duration) && a.AddedAt != nil && a.AddedAt.Equal(b.AddedAt.Time) && equal(a.Artist, b.Artist) && source(a) == source(b)
}

func sameAudio(a, b cdb.CatalogTrack) bool {
	return a.AudioFingerprint != nil && equal(a.AudioFingerprint, b.AudioFingerprint)
}

func sameSong(a, b cdb.CatalogTrack) bool {
	return identity(a) == identity(b) && (source(a) != "" || common(a.Duration, b.Duration))
}

func source(ct cdb.CatalogTrack) string {
	var ids struct {
		URL string `json:"url"`
	}
	if ct.ExternalIds != nil {
		_ = json.Unmarshal([]byte(*ct.ExternalIds), &ids)
	}
	return ids.URL
}

func identity(ct cdb.CatalogTrack) string {
	return source(ct) + "\x00" + fold(ct.Isrc) + "\x00" + fold(ct.Artist) + "\x00" + fold(ct.Title)
}

func fold(s *string) string { return strings.ToLower(convert.OrEmpty(s)) }

func (im *importer) add(f found) {
	im.changes.Added++
	id := identity(f.row)
	uuid, ok := im.tracks[id]
	if !ok || source(f.row) == "" {
		t := im.known.trackPaths[*f.row.FilePath]
		if uuid = t.Uuid; uuid == "" || t.Title != nil && !strings.EqualFold(*t.Title, *f.row.Title) || t.FileSize != nil && *t.FileSize != *f.row.FileSize {
			uuid = im.canonical(f.row)
			if f.art != nil {
				f.art.TrackUuid = uuid
				im.lib.ArtworkFiles = append(im.lib.ArtworkFiles, *f.art)
			}
		}
		im.tracks[id] = uuid
	}
	f.row.TrackUuid = uuid
	im.added[f.row.Uuid] = true
	im.present[f.file] = f.row.Uuid
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, f.row)
}

func (im *importer) update(i int, f found) {
	old := im.known.rows[i]
	row := f.row
	row.TrackUuid, row.Uuid = old.TrackUuid, old.Uuid
	if sameFile(old, row) || sameAudio(old, row) {
		row.ObservedAt = old.ObservedAt
	}
	if sameFile(old, row) {
		im.changes.Moved++
	} else {
		im.changes.Changed++
	}
	im.known.claimed[i], im.known.dirtyRows[i], im.known.rows[i] = true, true, row
	im.relocated[row.Uuid] = !equal(old.FilePath, row.FilePath)
	im.present[f.file] = row.Uuid
	if source(row) != "" {
		im.tracks[identity(row)] = row.TrackUuid
	}
	if t := im.known.tracks[row.TrackUuid]; equal(t.FilePath, old.FilePath) {
		im.follow(t.Uuid, old, row)
		im.covers[t.Uuid] = f.art
	} else {
		im.art[row.Uuid] = f.art
	}
}

func (im *importer) follow(track string, old, row cdb.CatalogTrack) {
	im.known.edit(track, func(t cdb.Track) cdb.Track { return im.merge(t, old, row) })
}

// ! A field follows its tag only while it still holds the tag's last value, so edits and analyzed tempos and
// ! keys stay.
func (im *importer) merge(t cdb.Track, old, row cdb.CatalogTrack) cdb.Track {
	follow(&t.Bitrate, old.Bitrate, row.Bitrate)
	follow(&t.Bpm100, old.Bpm100, row.Bpm100)
	follow(&t.Comment, old.Comment, row.Comment)
	follow(&t.DiscCount, old.DiscCount, row.DiscCount)
	follow(&t.DiscNumber, old.DiscNumber, row.DiscNumber)
	follow(&t.Duration, old.Duration, row.Duration)
	follow(&t.FileName, old.FileName, row.FileName)
	follow(&t.FilePath, old.FilePath, row.FilePath)
	follow(&t.FileSize, old.FileSize, row.FileSize)
	follow(&t.Genre, old.Genre, row.Genre)
	follow(&t.Isrc, old.Isrc, row.Isrc)
	follow(&t.Key, old.Key, row.Key)
	follow(&t.RecordLabel, old.RecordLabel, row.RecordLabel)
	follow(&t.ReleasedAt, old.ReleasedAt, row.ReleasedAt)
	follow(&t.SampleDepth, old.SampleDepth, row.SampleDepth)
	follow(&t.SampleRate, old.SampleRate, row.SampleRate)
	follow(&t.Title, old.Title, row.Title)
	follow(&t.TrackCount, old.TrackCount, row.TrackCount)
	follow(&t.TrackNumber, old.TrackNumber, row.TrackNumber)
	follow(&t.Year, old.Year, row.Year)
	for _, a := range []struct {
		old, row *string
		uuid     **string
	}{{old.Artist, row.Artist, &t.ArtistUuid}, {old.Composer, row.Composer, &t.ComposerUuid}} {
		if !equal(a.old, a.row) && equal(im.artistName(*a.uuid), a.old) {
			*a.uuid = im.artist(a.row)
		}
	}
	var album cdb.Album
	if t.AlbumUuid != nil {
		album = im.known.albums[*t.AlbumUuid]
	}
	if retitled := !equal(old.Album, row.Album) || !equal(old.AlbumArtist, row.AlbumArtist); retitled && equal(album.Name, old.Album) && (t.AlbumUuid == nil || equal(im.artistName(album.ArtistUuid), old.AlbumArtist)) {
		t.AlbumUuid = im.album(row.Album, row.AlbumArtist, filepath.ToSlash(filepath.Dir(*row.FilePath)))
	}
	return t
}

func (im *importer) artistName(uuid *string) *string {
	if uuid == nil {
		return nil
	}
	name, ok := im.known.artists[*uuid]
	if !ok {
		return nil
	}
	return &name
}

func follow[T comparable](field **T, old, row *T) {
	if equal(*field, old) {
		*field = row
	}
}

func common[T comparable](a, b *T) bool { return a != nil && equal(a, b) }

func equal[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (im *importer) miss() {
	for i := range im.known.rows {
		if r := &im.known.rows[i]; !im.known.claimed[i] && r.FileUri != nil {
			r.FileUri = nil
			im.known.dirtyRows[i] = true
			im.changes.Missing++
		}
	}
}

// ! A track whose file is gone takes over another copy's path. Without one it keeps its path, unless
// ! another track's file is there now. A path that never came from the folder is left alone.
func (im *importer) repoint() {
	owners, copies := map[string]string{}, map[string][]cdb.CatalogTrack{}
	for _, r := range slices.Concat(im.known.rows, im.lib.CatalogTracks) {
		if r.FileUri != nil && r.FilePath != nil {
			owners[*r.FilePath] = r.TrackUuid
			copies[r.TrackUuid] = append(copies[r.TrackUuid], r)
		}
	}
	for _, r := range im.known.rows {
		t := im.known.tracks[r.TrackUuid]
		here := copies[t.Uuid]
		old, listed := im.known.before[r.Uuid], true
		if t.FilePath != nil {
			old, listed = im.known.was[t.Uuid+*t.FilePath]
		}
		if !listed || t.FilePath == nil && len(here) == 0 || slices.ContainsFunc(here, func(c cdb.CatalogTrack) bool { return equal(c.FilePath, t.FilePath) }) {
			continue
		}
		if len(here) > 0 {
			im.follow(t.Uuid, old, here[0])
			if art, changed := im.art[here[0].Uuid]; changed {
				im.covers[t.Uuid] = art
			}
			im.known.edit(t.Uuid, func(t cdb.Track) cdb.Track {
				t.FileName, t.FilePath, t.FileSize = here[0].FileName, here[0].FilePath, here[0].FileSize
				return t
			})
		} else if owner, taken := owners[*t.FilePath]; taken && owner != t.Uuid {
			im.known.edit(t.Uuid, func(t cdb.Track) cdb.Track {
				t.FilePath = nil
				return t
			})
		}
	}
}

func (im *importer) save(ctx context.Context, db *sql.DB) error {
	if im.known.exists && !im.changes.Any() && len(im.known.dirtyRows) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if im.known.exists {
		if _, err := tx.ExecContext(ctx, "UPDATE catalogs SET name=?, source_uri=?, updated_at=? WHERE uuid=?", im.catalog.Name, im.catalog.SourceUri, im.catalog.UpdatedAt, im.catalog.Uuid); err != nil {
			return err
		}
	}
	if err := cdb.SaveTx(ctx, tx, im.lib); err != nil {
		return err
	}
	q := cdb.New(tx)
	tracks, err := q.ListTracks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tracks {
		edits := im.known.edits[t.Uuid]
		if len(edits) == 0 {
			continue
		}
		for _, edit := range edits {
			t = edit(t)
		}
		if err := q.UpsertTrack(ctx, cdb.UpsertTrackParams(t)); err != nil {
			return err
		}
	}
	for playlist, entries := range im.refills {
		if err := im.refill(ctx, tx, playlist, entries); err != nil {
			return err
		}
	}
	for _, p := range im.playlistRows {
		if err := q.UpsertCatalogPlaylist(ctx, cdb.UpsertCatalogPlaylistParams(p)); err != nil {
			return err
		}
	}
	for i := range im.known.dirtyRows {
		if err := q.UpsertCatalogTrack(ctx, cdb.UpsertCatalogTrackParams(im.known.rows[i])); err != nil {
			return err
		}
	}
	for track, art := range im.covers {
		if err := setCover(ctx, tx, track, art); err != nil {
			return err
		}
	}
	if err := cdb.Validate(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func setCover(ctx context.Context, tx *sql.Tx, track string, art *cdb.ArtworkFile) error {
	var index int64
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(min(file_index) FILTER (WHERE provider=?), max(file_index)+1, 0) FROM artwork_files WHERE track_uuid=?", Provider, track).Scan(&index); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM artwork_files WHERE track_uuid=? AND provider=? AND (? OR file_index<>?)", track, Provider, art == nil, index); err != nil || art == nil {
		return err
	}
	file := *art
	file.FileIndex, file.TrackUuid = index, track
	return cdb.New(tx).UpsertArtworkFile(ctx, cdb.UpsertArtworkFileParams(file))
}
