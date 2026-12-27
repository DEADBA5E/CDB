package traktor

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/names"
	"github.com/cockroachdb/errors"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	SkipDuplicate  = "duplicate"
	SkipNoLocation = "no_location"
	SkipUnknown    = "unknown"
)

const (
	FileMissing = "missing"
	FileOutside = "outside"
)

const (
	CueFadeIn  = "fade_in"
	CueFadeOut = "fade_out"
	CueHot     = "hot_cue"
	CueLoad    = "load"
	CueMemory  = "memory_cue"
)

// ! unnamed is the name Traktor gives a cue that has none.
const unnamed = "n.n."

var (
	ErrHasTracks = errors.New("already has tracks")
	ErrImported  = errors.New("already imported")
	ErrNoFiles   = errors.New("no file found")
)

// ! Skipped is what an import leaves out: entries keyed by skip reason, the playlist entries whose
// ! track it left out or that name no entry, and smart playlists by name. It also lists the entries
// ! it imported without a file, keyed by FileMissing or FileOutside. Playlist entries name their
// ! playlist by its path, such as Sets/Friday.
type Skipped struct {
	Entries         map[string][]SkippedEntry
	NoFile          map[string][]SkippedEntry
	PlaylistEntries []PlaylistEntry
	SmartPlaylists  []string
}

// ! File is where the import looked for the entry's file, after the maps.
type SkippedEntry struct {
	Entry Entry
	File  string
}

type PlaylistEntry struct {
	Key      string
	Playlist string
	Reason   string
}

// ! Import saves the collection file into db, which must have no tracks yet, as a new catalog, and
// ! reports what it left out. It reads only the collection, and looks up its files without opening them.
// ! An entry whose file is missing or outside the library folder comes in without a file, as the
// ! iTunes import brings in a track stored elsewhere.
func Import(ctx context.Context, db *sql.DB, file string, opts Options) (cdb.Catalog, Skipped, error) {
	if err := cdb.CheckWritable(ctx, db); err != nil {
		return cdb.Catalog{}, Skipped{}, errors.Wrap(err, "traktor")
	}
	c, err := ReadFile(ctx, file)
	if err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	lib, skipped, err := ToCDB(ctx, c, opts)
	if err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := checkNew(ctx, db, lib.Catalogs[0], c.Path); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := checkEmpty(ctx, db, c.Path); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := checkFiles(lib, c.Path, opts); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return cdb.Catalog{}, Skipped{}, err
	}
	return lib.Catalogs[0], skipped, nil
}

func checkNew(ctx context.Context, db *sql.DB, c cdb.Catalog, nml string) error {
	if c.SourceUri == nil {
		return nil
	}
	var imported bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalogs WHERE source_uri = ?)", *c.SourceUri).Scan(&imported)
	if err != nil {
		return errors.Wrap(err, "traktor")
	}
	if !imported {
		return nil
	}
	return errors.Newf("traktor: %s was %w into %s", nml, ErrImported, libraryFile(ctx, db))
}

// ! checkEmpty refuses a library that has tracks from another source: an import makes a track for each
// ! of its files, so a file the library already has would be listed twice.
func checkEmpty(ctx context.Context, db *sql.DB, nml string) error {
	var tracks bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tracks)").Scan(&tracks); err != nil {
		return errors.Wrap(err, "traktor")
	}
	if !tracks {
		return nil
	}
	return errors.Newf("traktor: %s %w from another source, which would be listed twice; import %s into a new library", libraryFile(ctx, db), ErrHasTracks, nml)
}

// ! checkFiles refuses a collection none of whose files was found in the library folder, which comes
// ! from maps that don't say where the files are now; the import can then run again with others. A
// ! collection with no tracks comes in empty, as an iTunes export with none does.
func checkFiles(lib cdb.Library, nml string, opts Options) error {
	if len(lib.Tracks) == 0 {
		return nil
	}
	for _, t := range lib.Tracks {
		if t.FilePath != nil {
			return nil
		}
	}
	root, _ := filepath.Abs(opts.Root)
	return errors.Newf("traktor: %w for any entry of %s in %s; use -map to say where its files are now", ErrNoFiles, nml, root)
}

func libraryFile(ctx context.Context, db *sql.DB) string {
	var file string
	if err := db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil || file == "" {
		return "this library"
	}
	return file
}

type importer struct {
	albums   map[string]string
	artists  map[string]string
	catalog  cdb.Catalog
	ctx      context.Context
	files    map[string]string
	keys     map[string]string
	lib      cdb.Library
	observed *cdb.Time
	opts     Options
	reasons  map[string]string
	skipped  Skipped
}

// ! ToCDB turns the collection into a catalog. It looks up each entry's file to tell the ones that are
// ! missing, and saves nothing.
func ToCDB(ctx context.Context, c Collection, opts Options) (cdb.Library, Skipped, error) {
	opts, err := opts.absolute()
	if err != nil {
		return cdb.Library{}, Skipped{}, err
	}
	now := cdb.Now()
	im := &importer{
		albums:   map[string]string{},
		artists:  map[string]string{},
		catalog:  cdb.Catalog{CreatedAt: &now, Kind: CatalogKind, Name: new(catalogName(c.Path)), UpdatedAt: &now, Uuid: cdb.NewUUID()},
		ctx:      ctx,
		files:    map[string]string{},
		keys:     map[string]string{},
		observed: timestamp(c.Modified),
		opts:     opts,
		reasons:  map[string]string{},
		skipped:  Skipped{Entries: map[string][]SkippedEntry{}, NoFile: map[string][]SkippedEntry{}},
	}
	if c.Path != "" {
		im.catalog.SourceUri = new(fileURI(c.Path))
	}
	im.lib.Catalogs = []cdb.Catalog{im.catalog}
	for _, e := range c.Entries {
		if err := ctx.Err(); err != nil {
			return im.lib, im.skipped, err
		}
		if err := im.entry(e); err != nil {
			return im.lib, im.skipped, err
		}
	}
	im.playlists(c.Playlists, nil, "")
	im.lib.CatalogPlaylists = parentsFirst(im.lib.CatalogPlaylists)
	return im.lib, im.skipped, nil
}

func (o Options) absolute() (Options, error) {
	if o.Root == "" {
		return o, errors.New("traktor: no library folder to keep track paths relative to")
	}
	root, err := filepath.Abs(o.Root)
	if err != nil {
		return o, errors.Wrap(err, "traktor")
	}
	maps := make([]Map, len(o.Maps))
	for i, m := range o.Maps {
		to, err := filepath.Abs(filepath.FromSlash(m.New))
		if err != nil {
			return o, errors.Wrap(err, "traktor")
		}
		maps[i] = Map{New: filepath.ToSlash(to), Old: m.Old}
	}
	return Options{Maps: maps, Root: root}, nil
}

// ! catalogName is the collection's file name, or the name of its folder, such as Traktor 3.4.0, for
// ! Traktor's own collection.nml.
func catalogName(file string) string {
	if file == "" {
		return "Traktor"
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if strings.EqualFold(name, "collection") {
		return filepath.Base(filepath.Dir(file))
	}
	return name
}

func (im *importer) skip(e Entry, file, reason string) {
	im.skipped.Entries[reason] = append(im.skipped.Entries[reason], SkippedEntry{Entry: e, File: file})
	if reason != SkipDuplicate {
		im.reasons[names.Key(e.Location.Key())] = reason
	}
}

func (im *importer) entry(e Entry) error {
	key := names.Key(e.Location.Key())
	file := im.opts.Resolve(e.Location)
	if file == "" {
		im.skip(e, file, SkipNoLocation)
		return nil
	}
	if _, ok := im.keys[key]; ok || im.reasons[key] != "" {
		im.skip(e, file, SkipDuplicate)
		return nil
	}
	if ct, ok := im.files[names.Key(file)]; ok {
		im.keys[key] = ct
		im.skip(e, file, SkipDuplicate)
		return nil
	}
	written := e.Location.written()
	ctPath, size := written, (*int64)(nil)
	rel, inside := relPath(im.opts.Root, file)
	switch n, found := regularFile(file); {
	case !inside:
		im.skipped.NoFile[FileOutside] = append(im.skipped.NoFile[FileOutside], SkippedEntry{Entry: e, File: file})
	case !found:
		im.skipped.NoFile[FileMissing] = append(im.skipped.NoFile[FileMissing], SkippedEntry{Entry: e, File: file})
	default:
		ctPath, size = rel, &n
	}
	ids, err := json.Marshal(map[string]string{"location": e.Location.Key()})
	if err != nil {
		return errors.Wrap(err, "traktor: external ids")
	}
	bpm, camelot := bpm100(e.BPM), musicalKey(e)
	ct := cdb.CatalogTrack{
		AddedAt:     timestamp(e.ImportDate),
		Album:       text(e.Album),
		Artist:      text(e.Artist),
		Bitrate:     bitrate(e),
		Bpm100:      bpm,
		CatalogUuid: im.catalog.Uuid,
		Comment:     text(e.Comment),
		Duration:    duration(e.Playtime),
		ExternalIds: new(string(ids)),
		FileName:    new(path.Base(ctPath)),
		FilePath:    &ctPath,
		FileSize:    size,
		FileUri:     new(fileURI(written)),
		Genre:       text(e.Genre),
		Key:         camelot,
		ObservedAt:  im.observed,
		PlayCount:   positive(e.PlayCount),
		Provider:    Provider,
		Rating:      rating(e.Ranking),
		RecordLabel: text(e.Label),
		ReleasedAt:  releaseDay(e.ReleaseDate),
		Remixer:     text(e.Remixer),
		Title:       text(e.Title),
		TrackNumber: positive(e.TrackNumber),
		Uuid:        cdb.NewUUID(),
		Year:        year(e.ReleaseDate),
	}
	track := cdb.Track{
		AddedAt:     ct.AddedAt,
		AlbumUuid:   im.album(ct.Album, path.Dir(written)),
		ArtistUuid:  im.artist(ct.Artist),
		Bitrate:     ct.Bitrate,
		Bpm100:      ct.Bpm100,
		Comment:     ct.Comment,
		Duration:    ct.Duration,
		FileSize:    ct.FileSize,
		Genre:       ct.Genre,
		Key:         ct.Key,
		PlayCount:   ct.PlayCount,
		Rating:      ct.Rating,
		RecordLabel: ct.RecordLabel,
		ReleasedAt:  ct.ReleasedAt,
		RemixerUuid: im.artist(ct.Remixer),
		Title:       ct.Title,
		TrackNumber: ct.TrackNumber,
		Uuid:        cdb.NewUUID(),
		Year:        ct.Year,
	}
	if size != nil {
		track.FileName, track.FilePath = ct.FileName, ct.FilePath
	}
	ct.TrackUuid = track.Uuid
	im.lib.Tracks = append(im.lib.Tracks, track)
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, ct)
	im.keys[key], im.files[names.Key(file)] = ct.Uuid, ct.Uuid
	return im.analysis(e, track)
}

func (im *importer) analysis(e Entry, track cdb.Track) error {
	cues, err := im.cues(e)
	if err != nil {
		return err
	}
	beats, err := im.grid(e)
	if err != nil {
		return err
	}
	if track.Bpm100 == nil && track.Key == nil && len(cues) == 0 && beats == nil {
		return nil
	}
	a := cdb.Analysis{Bpm100: track.Bpm100, Key: track.Key, Provider: new(Provider), Selected: 1, TrackUuid: track.Uuid, Uuid: cdb.NewUUID()}
	im.lib.Analyses = append(im.lib.Analyses, a)
	for _, c := range cues {
		c.AnalysisUuid = a.Uuid
		im.lib.Cues = append(im.lib.Cues, c)
	}
	if beats == nil {
		return nil
	}
	data, err := cdb.EncodeBeats(beats)
	if err != nil {
		return errors.Wrapf(err, "traktor: %s", e.Location.Key())
	}
	im.lib.BeatGrids = append(im.lib.BeatGrids, cdb.BeatGrid{AnalysisUuid: a.Uuid, BeatsJson: data})
	return nil
}

func (im *importer) cues(e Entry) ([]cdb.Cue, error) {
	var out []cdb.Cue
	for _, c := range e.Cues {
		if err := im.ctx.Err(); err != nil {
			return nil, err
		}
		hot := c.HotCue >= 0 && c.HotCue < hotCues
		if c.Type == CueTypeGrid && !hot || !finite(c.Start) {
			continue
		}
		cue := cdb.Cue{CueIndex: int64(len(out)), Kind: new(CueMemory), Source: new(Provider), TimeMs: new(ms(c.Start))}
		if c.Name != unnamed {
			cue.Comment = text(c.Name)
		}
		if hot {
			cue.HotCue, cue.Kind = new(hotCueSlot(c.HotCue)), new(CueHot)
		}
		switch c.Type {
		case CueTypeFadeIn:
			cue.Kind = new(CueFadeIn)
		case CueTypeFadeOut:
			cue.Kind = new(CueFadeOut)
		case CueTypeLoad:
			cue.Kind = new(CueLoad)
		case CueTypeLoop:
			if c.Len > 0 && finite(c.Len) {
				cue.LoopTimeMs = new(ms(c.Start + c.Len))
			}
		}
		out = append(out, cue)
	}
	return out, nil
}

// ! hotCues is how many hot cue slots Traktor has; a cue on any other slot is a memory cue. A grid
// ! marker on a hot cue slot is that hot cue as well as a downbeat of the grid.
const hotCues = 8

// ! hotCueSlot numbers Traktor's hot cues 1 to 8 as the other tools for CDB number hot cues A to H: 1 to 3,
// ! then 5 to 9.
func hotCueSlot(i int64) int64 {
	if i >= 3 {
		return i + 2
	}
	return i + 1
}

// ! maxGridSeconds is the longest track given a beat grid. With the fastest tempo CDB stores, it
// ! bounds a grid to under 600,000 beats, however damaged the collection.
const maxGridSeconds = 15 * 60 * 60

// ! grid is the beat grid the grid markers give at the entry's tempo, from the start of the track to its
// ! end. Each marker is a downbeat and starts the grid again from there. A marker more than a bar
// ! before the start or after the end is ignored.
func (im *importer) grid(e Entry) ([]cdb.Beat, error) {
	bpm := bpm100(e.BPM)
	if bpm == nil || *bpm > math.MaxUint16 || duration(e.Playtime) == nil || e.Playtime > maxGridSeconds {
		return nil, nil
	}
	period, end := 60000/e.BPM, e.Playtime*1000
	var markers []float64
	for _, c := range e.Cues {
		if c.Type == CueTypeGrid && finite(c.Start) && c.Start >= -4*period && c.Start <= end {
			markers = append(markers, c.Start)
		}
	}
	if len(markers) == 0 {
		return nil, nil
	}
	slices.Sort(markers)
	beats := []cdb.Beat{}
	add := func(t float64, k int) {
		if t >= 0 && t < end {
			beats = append(beats, cdb.Beat{int64(((k%4)+4)%4 + 1), *bpm, int64(math.Floor(t)), int64(math.Round(t * 1000))})
		}
	}
	for k := int(math.Ceil(-markers[0] / period)); k < 0; k++ {
		add(markers[0]+float64(k)*period, k)
	}
	for i, m := range markers {
		stop := end
		if i+1 < len(markers) {
			stop = markers[i+1] - period/2
		}
		n := int(math.Ceil((stop - m) / period))
		for k := range max(n, 0) {
			if k%4096 == 0 {
				if err := im.ctx.Err(); err != nil {
					return nil, err
				}
			}
			add(m+float64(k)*period, k)
		}
	}
	return beats, nil
}

// ! musicalKey reads Traktor's key number, 0 to 11 for C to B major and 12 to 23 for C to B minor, or
// ! else the key Traktor shows, in Open Key, Camelot or by name.
func musicalKey(e Entry) *string {
	if e.MusicalKey != nil && *e.MusicalKey >= 0 && *e.MusicalKey < 24 {
		v := *e.MusicalKey
		code := (v%12 + 3) % 12
		if v >= 12 {
			code += 12
		}
		if k, ok := cdb.KeyFromRekordboxCode(int(code)); ok {
			return &k
		}
	}
	if k, ok := openKey(e.Key); ok {
		return &k
	}
	if k, ok := cdb.KeyFromName(e.Key); ok {
		return &k
	}
	return nil
}

// ! openKey reads an Open Key such as 1m, which is Camelot 8A: both go round the circle of fifths.
func openKey(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 2 {
		return "", false
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n < 1 || n > 12 {
		return "", false
	}
	switch s[len(s)-1] {
	case 'm':
		return strconv.Itoa((n+6)%12+1) + "A", true
	case 'd':
		return strconv.Itoa((n+6)%12+1) + "B", true
	}
	return "", false
}

// ! rating turns Traktor's ranking, 0 to 255 with 51 a star, into iTunes' 0 to 100 with 20 a star.
func rating(ranking int64) *int64 {
	return positive((min(ranking, 255)*100 + 127) / 255)
}

// ! lossy are the formats whose bitrate can't be above a CD's 1411 kbps. Traktor writes 2822 kbps
// ! for many AAC files.
var lossy = []string{".aac", ".m4a", ".mp3", ".mp4", ".ogg", ".opus", ".wma"}

const cdKbps = 1411

func bitrate(e Entry) *int64 {
	kbps := positive((e.Bitrate + 500) / 1000)
	if kbps != nil && *kbps > cdKbps && slices.Contains(lossy, strings.ToLower(path.Ext(e.Location.File))) {
		return nil
	}
	return kbps
}

func bpm100(bpm float64) *int64 {
	if !finite(bpm) || bpm*100 > math.MaxInt32 {
		return nil
	}
	return positive(int64(math.Round(bpm * 100)))
}

func duration(seconds float64) *int64 {
	if !finite(seconds) || seconds > math.MaxInt32 {
		return nil
	}
	return positive(int64(math.Round(seconds)))
}

func finite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func ms(t float64) int64 {
	return max(0, int64(math.Round(min(t, math.MaxInt32))))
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

// ! album groups tracks by album name and the folder the collection names, since Traktor keeps no
// ! album artist.
func (im *importer) album(name *string, dir string) *string {
	if name == nil {
		return nil
	}
	k := dir + "\x00" + *name
	uuid, ok := im.albums[k]
	if !ok {
		uuid = cdb.NewUUID()
		im.albums[k] = uuid
		im.lib.Albums = append(im.lib.Albums, cdb.Album{Name: name, Uuid: uuid})
	}
	return &uuid
}

func (im *importer) playlists(nodes []Node, parent *string, folder string) {
	var position int64
	for _, n := range nodes {
		name := n.Name
		if folder != "" {
			name = folder + "/" + n.Name
		}
		if n.Kind == NodeSmartlist {
			im.skipped.SmartPlaylists = append(im.skipped.SmartPlaylists, n.Name)
			continue
		}
		cp := cdb.CatalogPlaylist{CatalogUuid: im.catalog.Uuid, Kind: n.Kind, Name: n.Name, ParentUuid: parent, Uuid: cdb.NewUUID()}
		var entries []cdb.CatalogPlaylistTrack
		for _, key := range n.Keys {
			ct, ok := im.keys[names.Key(key)]
			if !ok {
				reason, ok := im.reasons[names.Key(key)]
				if !ok {
					reason = SkipUnknown
				}
				im.skipped.PlaylistEntries = append(im.skipped.PlaylistEntries, PlaylistEntry{Key: key, Playlist: name, Reason: reason})
				continue
			}
			entries = append(entries, cdb.CatalogPlaylistTrack{CatalogTrackUuid: ct, CatalogUuid: im.catalog.Uuid, PlaylistUuid: cp.Uuid, Position: int64(len(entries) + 1)})
		}
		position++
		cp.Position = position
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, cp)
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, entries...)
		if n.Kind == NodeFolder {
			im.playlists(n.Children, &cp.Uuid, name)
		}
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

func timestamp(t time.Time) *cdb.Time {
	if t.IsZero() {
		return nil
	}
	return new(cdb.NewTime(t))
}

// ! releaseDay leaves out January 1, which Traktor writes for a release it knows only the year of.
func releaseDay(t time.Time) *cdb.Time {
	if t.IsZero() || t.Month() == time.January && t.Day() == 1 {
		return nil
	}
	return timestamp(t)
}

func year(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	return positive(int64(t.Year()))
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

func fileURI(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Path: p, Scheme: "file"}).String()
}
