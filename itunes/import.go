package itunes

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrHasTracks = errors.New("already has tracks")
	ErrImported  = errors.New("already imported")
)

// ! Import saves the library file into db, which must have no tracks yet, as a new catalog, and reports
// ! what it left out.
func Import(ctx context.Context, db *sql.DB, file string) (cdb.Catalog, Skipped, error) {
	if err := cdb.CheckWritable(ctx, db); err != nil {
		return cdb.Catalog{}, Skipped{}, errors.Wrap(err, "itunes")
	}
	l, err := ReadFile(ctx, file)
	if err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	lib, err := ToCDB(l)
	if err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := checkNew(ctx, db, lib.Catalogs[0], l.Path); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := checkEmpty(ctx, db, l.Path); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	return lib.Catalogs[0], l.Skipped(), nil
}

func checkNew(ctx context.Context, db *sql.DB, c cdb.Catalog, xml string) error {
	if c.SourceUri == nil {
		return nil
	}
	path, id, _ := strings.Cut(*c.SourceUri, "#")
	rows, err := db.QueryContext(ctx, "SELECT kind, source_uri FROM catalogs WHERE source_uri IS NOT NULL")
	if err != nil {
		return errors.Wrap(err, "itunes")
	}
	defer rows.Close()
	var imported bool
	for rows.Next() && !imported {
		var kind, uri string
		if err := rows.Scan(&kind, &uri); err != nil {
			return errors.Wrap(err, "itunes")
		}
		p, i, _ := strings.Cut(uri, "#")
		imported = p == path || kind == CatalogKind && id != "" && i == id
	}
	if err := rows.Err(); err != nil {
		return errors.Wrap(err, "itunes")
	}
	if !imported {
		return nil
	}
	return errors.Newf("itunes: %s was %w into %s", xml, ErrImported, libraryFile(ctx, db))
}

// ! checkEmpty refuses a library that has tracks from another source: an import makes a track for each
// ! of its files, so a file the library already has would be listed twice.
func checkEmpty(ctx context.Context, db *sql.DB, xml string) error {
	var tracks bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tracks)").Scan(&tracks); err != nil {
		return errors.Wrap(err, "itunes")
	}
	if !tracks {
		return nil
	}
	return errors.Newf("itunes: %s %w from another source, which would be listed twice; import %s into a new library", libraryFile(ctx, db), ErrHasTracks, xml)
}

func libraryFile(ctx context.Context, db *sql.DB) string {
	var file string
	if err := db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil || file == "" {
		return "this library"
	}
	return file
}

type importer struct {
	albums        map[string]string
	artists       map[string]string
	catalog       cdb.Catalog
	catalogTracks map[int64]string
	lib           cdb.Library
	observed      *cdb.Time
}

func ToCDB(l Library) (cdb.Library, error) {
	now := cdb.Now()
	im := &importer{
		albums:        map[string]string{},
		artists:       map[string]string{},
		catalog:       cdb.Catalog{CreatedAt: &now, Kind: CatalogKind, Name: new(catalogName(l.Path)), UpdatedAt: &now, Uuid: cdb.NewUUID()},
		catalogTracks: map[int64]string{},
		observed:      timestamp(l.Date),
	}
	if l.Path != "" {
		im.catalog.SourceUri = new(sourceURI(l.Path, l.PersistentID))
	}
	im.lib.Catalogs = []cdb.Catalog{im.catalog}
	for _, t := range l.Tracks {
		if t.SkipReason() != "" {
			continue
		}
		if err := im.track(t, l.RelPath(t)); err != nil {
			return im.lib, err
		}
	}
	im.playlists(l.Playlists)
	return im.lib, nil
}

func catalogName(file string) string {
	if file == "" {
		return "iTunes Library"
	}
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (im *importer) track(t Track, rel string) error {
	filePath := t.FilePath()
	ids, err := json.Marshal(map[string]any{"persistent_id": t.PersistentID, "track_id": t.ID})
	if err != nil {
		return errors.Wrap(err, "itunes: external ids")
	}
	ct := cdb.CatalogTrack{
		AddedAt:     timestamp(t.DateAdded),
		Album:       text(t.Album),
		AlbumArtist: text(t.AlbumArtist),
		Artist:      text(t.Artist),
		Bitrate:     positive(t.BitRate),
		Bpm100:      positive(t.BPM * 100),
		CatalogUuid: im.catalog.Uuid,
		Comment:     text(t.Comments),
		Composer:    text(t.Composer),
		DiscCount:   positive(t.DiscCount),
		DiscNumber:  positive(t.DiscNumber),
		Duration:    positive((t.TotalTime + 500) / 1000),
		ExternalIds: new(string(ids)),
		FileName:    new(path.Base(filePath)),
		FilePath:    &filePath,
		FileSize:    positive(t.Size),
		FileUri:     &t.Location,
		Genre:       text(t.Genre),
		ObservedAt:  im.observed,
		PlayCount:   positive(t.PlayCount),
		Provider:    Provider,
		ReleasedAt:  day(t.ReleaseDate),
		SampleRate:  positive(t.SampleRate),
		Title:       text(t.Name),
		TrackCount:  positive(t.TrackCount),
		TrackNumber: positive(t.TrackNumber),
		Uuid:        cdb.NewUUID(),
		Year:        positive(t.Year),
	}
	if !t.RatingComputed {
		ct.Rating = positive(t.Rating)
	}
	track := cdb.Track{
		AddedAt:      ct.AddedAt,
		AlbumUuid:    im.album(ct.Album, ct.AlbumArtist, path.Dir(filePath)),
		ArtistUuid:   im.artist(ct.Artist),
		Bitrate:      ct.Bitrate,
		Bpm100:       ct.Bpm100,
		Comment:      ct.Comment,
		ComposerUuid: im.artist(ct.Composer),
		DiscCount:    ct.DiscCount,
		DiscNumber:   ct.DiscNumber,
		Duration:     ct.Duration,
		FileSize:     ct.FileSize,
		Genre:        ct.Genre,
		PlayCount:    ct.PlayCount,
		Rating:       ct.Rating,
		ReleasedAt:   ct.ReleasedAt,
		SampleRate:   ct.SampleRate,
		Title:        ct.Title,
		TrackCount:   ct.TrackCount,
		TrackNumber:  ct.TrackNumber,
		Uuid:         cdb.NewUUID(),
		Year:         ct.Year,
	}
	if rel != "" {
		track.FileName, track.FilePath = new(path.Base(rel)), &rel
		ct.FileName, ct.FilePath = track.FileName, track.FilePath
	}
	ct.TrackUuid = track.Uuid
	im.lib.Tracks = append(im.lib.Tracks, track)
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, ct)
	if t.ID != 0 {
		im.catalogTracks[t.ID] = ct.Uuid
	}
	return nil
}

func (im *importer) artist(name *string) *string {
	if name == nil {
		return nil
	}
	k := cases.Fold().String(norm.NFC.String(*name))
	uuid, ok := im.artists[k]
	if !ok {
		uuid = cdb.NewUUID()
		im.artists[k] = uuid
		im.lib.Artists = append(im.lib.Artists, cdb.Artist{Name: name, Uuid: uuid})
	}
	return &uuid
}

func (im *importer) album(name, artist *string, dir string) *string {
	if name == nil {
		return nil
	}
	artistUUID := im.artist(artist)
	k := dir + "\x00" + *name
	if artistUUID != nil {
		k = *artistUUID + "\x00" + *name
	}
	uuid, ok := im.albums[k]
	if !ok {
		uuid = cdb.NewUUID()
		im.albums[k] = uuid
		im.lib.Albums = append(im.lib.Albums, cdb.Album{ArtistUuid: artistUUID, Name: name, Uuid: uuid})
	}
	return &uuid
}

func (im *importer) playlists(lists []Playlist) {
	keys := playlistKeys(lists)
	pids := map[string]int{}
	for _, p := range lists {
		pids[p.PersistentID]++
	}
	folders := map[string]string{}
	uuids := map[string]string{}
	for i, p := range lists {
		if p.BuiltIn || p.smartList() {
			continue
		}
		uuids[keys[i]] = cdb.NewUUID()
		if p.Folder && p.PersistentID != "" && pids[p.PersistentID] == 1 {
			folders[p.PersistentID] = keys[i]
		}
	}
	parents := map[string]string{}
	for i, p := range lists {
		if parent, ok := folders[p.ParentPersistentID]; ok && !p.BuiltIn && parent != keys[i] {
			parents[keys[i]] = parent
		}
	}
	for i := range lists {
		breakCycle(keys[i], parents)
	}
	var nodes []cdb.CatalogPlaylist
	positions := map[string]int64{}
	for i, p := range lists {
		uuid, ok := uuids[keys[i]]
		if !ok {
			continue
		}
		cp := cdb.CatalogPlaylist{CatalogUuid: im.catalog.Uuid, Kind: "playlist", Name: p.Name, Uuid: uuid}
		if p.Folder {
			cp.Kind = "folder"
		}
		if parent, ok := parents[keys[i]]; ok {
			cp.ParentUuid = new(uuids[parent])
		}
		positions[orEmpty(cp.ParentUuid)]++
		cp.Position = positions[orEmpty(cp.ParentUuid)]
		nodes = append(nodes, cp)
		if p.Folder {
			continue
		}
		var position int64
		for _, id := range p.Items {
			ct, ok := im.catalogTracks[id]
			if !ok {
				continue
			}
			position++
			im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, cdb.CatalogPlaylistTrack{CatalogTrackUuid: ct, CatalogUuid: im.catalog.Uuid, PlaylistUuid: uuid, Position: position})
		}
	}
	im.lib.CatalogPlaylists = parentsFirst(nodes)
}

// ! playlistKeys identifies each playlist by its persistent ID, or by its playlist ID or place in the
// ! list when the persistent ID is missing or repeated.
func playlistKeys(lists []Playlist) []string {
	pids, ids := map[string]int{}, map[int64]int{}
	for _, p := range lists {
		pids[p.PersistentID]++
		ids[p.ID]++
	}
	keys := make([]string, len(lists))
	for i, p := range lists {
		switch {
		case p.PersistentID != "" && pids[p.PersistentID] == 1:
			keys[i] = "persistent:" + p.PersistentID
		case p.ID != 0 && ids[p.ID] == 1:
			keys[i] = "id:" + strconv.FormatInt(p.ID, 10)
		default:
			keys[i] = "index:" + strconv.Itoa(i)
		}
	}
	return keys
}

func breakCycle(key string, parents map[string]string) {
	seen := map[string]bool{key: true}
	for p := parents[key]; p != ""; p = parents[p] {
		if p == key {
			delete(parents, key)
			return
		}
		if seen[p] {
			return
		}
		seen[p] = true
	}
}

func parentsFirst(nodes []cdb.CatalogPlaylist) []cdb.CatalogPlaylist {
	children := map[string][]cdb.CatalogPlaylist{}
	for _, p := range nodes {
		children[orEmpty(p.ParentUuid)] = append(children[orEmpty(p.ParentUuid)], p)
	}
	out := make([]cdb.CatalogPlaylist, 0, len(nodes))
	var walk func(parent string)
	walk = func(parent string) {
		for _, p := range children[parent] {
			out = append(out, p)
			walk(p.Uuid)
		}
	}
	walk("")
	return out
}

func day(t time.Time) *cdb.Time {
	if t.IsZero() {
		return nil
	}
	y, m, d := t.UTC().Date()
	return new(cdb.NewTime(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)))
}

func timestamp(t time.Time) *cdb.Time {
	if t.IsZero() {
		return nil
	}
	return new(cdb.NewTime(t))
}

func positive(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

func text(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ! sourceURI names the XML file, and the library in it by its persistent ID as the fragment, so a copy
// ! or link of the same export is known as imported.
func sourceURI(p, persistentID string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Fragment: persistentID, Path: p, Scheme: "file"}).String()
}
