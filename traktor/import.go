package traktor

import (
	"context"
	"encoding/json"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/convert"
	"github.com/DEADBA5E/CDB/internal/names"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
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

var ErrNoFiles = errors.New("no file found")

// ! Skipped is what an import leaves out: entries keyed by skip reason, the playlist entries whose
// ! track it left out or that name no entry, and smart playlists by name. It also lists the entries
// ! it imported without a file, keyed by FileMissing or FileOutside. Playlist entries name their
// ! playlist by its path, such as Sets/Friday. Cues has the entry of each cue that has no position.
type Skipped struct {
	Cues            []Entry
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

// ! Source is a Traktor collection. Read looks up its files without opening them, and an entry whose file is missing or
// ! outside the library folder comes in without a file, as the iTunes import brings in a track stored elsewhere.
type Source struct {
	File    string
	Options Options
}

func (s Source) Read(ctx context.Context) (cdb.Library, importer.Report, error) {
	c, err := ReadFile(ctx, s.File)
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	lib, skipped, err := ToCDB(ctx, c, s.Options)
	r := skipped.report()
	r.Damaged = c.Coerced
	return lib, r, err
}

// ! Check refuses a collection none of whose files was found in the library folder, which comes
// ! from maps that don't say where the files are now; the import can then run again with others. A
// ! collection with no tracks comes in empty, as an iTunes export with none does.
func (s Source) Check(lib cdb.Library) error {
	if len(lib.Tracks) == 0 {
		return nil
	}
	for _, t := range lib.Tracks {
		if t.FilePath != nil {
			return nil
		}
	}
	root, _ := filepath.Abs(s.Options.Root)
	return errors.Newf("traktor: %w for any entry of %s in %s; use -map to say where its files are now", ErrNoFiles, s.File, root)
}

type builder struct {
	catalog  cdb.Catalog
	ctx      context.Context
	entities *convert.Entities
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
	im := &builder{
		catalog:  convert.NewCatalog(CatalogKind, catalogName(c.Path)),
		ctx:      ctx,
		files:    map[string]string{},
		keys:     map[string]string{},
		observed: convert.Timestamp(c.Modified),
		opts:     opts,
		reasons:  map[string]string{},
		skipped:  Skipped{Entries: map[string][]SkippedEntry{}, NoFile: map[string][]SkippedEntry{}},
	}
	im.entities = convert.NewEntities(&im.lib)
	if c.Path != "" {
		im.catalog.SourceUri = new(convert.FileURI(c.Path, ""))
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
	im.lib.CatalogPlaylists = convert.Tree(im.lib.CatalogPlaylists)
	convert.Number(im.lib.CatalogPlaylists)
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

func (im *builder) skip(e Entry, file, reason string) {
	im.skipped.Entries[reason] = append(im.skipped.Entries[reason], SkippedEntry{Entry: e, File: file})
	if reason != SkipDuplicate {
		im.reasons[names.Key(e.Location.Key())] = reason
	}
}

func (im *builder) entry(e Entry) error {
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
	n, found := regularFile(file)
	if ct, ok := im.files[names.Key(file)]; ok && found {
		im.keys[key] = ct
		im.skip(e, file, SkipDuplicate)
		return nil
	}
	written := e.Location.written()
	ctPath, size := written, (*int64)(nil)
	rel, inside := relPath(im.opts.Root, file)
	switch {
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
		AddedAt:     convert.Timestamp(e.ImportDate),
		Album:       convert.Text(e.Album),
		Artist:      convert.Text(e.Artist),
		Bitrate:     bitrate(e),
		Bpm100:      bpm,
		CatalogUuid: im.catalog.Uuid,
		Comment:     convert.Text(e.Comment),
		Duration:    duration(e.Playtime),
		ExternalIds: new(string(ids)),
		FileName:    new(path.Base(ctPath)),
		FilePath:    &ctPath,
		FileSize:    size,
		FileUri:     new(convert.FileURI(written, "")),
		Genre:       convert.Text(e.Genre),
		Key:         camelot,
		ObservedAt:  im.observed,
		PlayCount:   convert.Positive(e.PlayCount),
		Provider:    Provider,
		Rating:      convert.Rating(e.Ranking, bestRanking),
		RecordLabel: convert.Text(e.Label),
		ReleasedAt:  releaseDay(e.ReleaseDate),
		Remixer:     convert.Text(e.Remixer),
		Title:       convert.Text(e.Title),
		TrackCount:  convert.Positive(e.TrackCount),
		TrackNumber: convert.Positive(e.TrackNumber),
		Uuid:        cdb.NewUUID(),
		Year:        year(e.ReleaseDate),
	}
	track := cdb.Track{
		AddedAt:     ct.AddedAt,
		AlbumUuid:   im.entities.Album(ct.Album, nil, path.Dir(written)),
		ArtistUuid:  im.entities.Artist(ct.Artist),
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
		RemixerUuid: im.entities.Artist(ct.Remixer),
		Title:       ct.Title,
		TrackCount:  ct.TrackCount,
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
	im.keys[key] = ct.Uuid
	if found {
		im.files[names.Key(file)] = ct.Uuid
	}
	return im.analysis(e, track)
}

func (im *builder) analysis(e Entry, track cdb.Track) error {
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

func (im *builder) cues(e Entry) ([]cdb.Cue, error) {
	var out []cdb.Cue
	for _, c := range e.Cues {
		if err := im.ctx.Err(); err != nil {
			return nil, err
		}
		hot := c.HotCue >= 0 && c.HotCue < hotCues
		if !finite(c.Start) {
			im.skipped.Cues = append(im.skipped.Cues, e)
			continue
		}
		if c.Type == CueTypeGrid && !hot {
			continue
		}
		cue := cdb.Cue{CueIndex: int64(len(out)), Kind: new(CueMemory), Source: new(Provider), TimeMs: new(ms(c.Start))}
		if c.Name != unnamed {
			cue.Comment = convert.Text(c.Name)
		}
		if hot {
			cue.HotCue, cue.Kind = new(cdb.HotCueNumber(c.HotCue+1)), new(CueHot)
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

// ! maxGridSeconds is the longest track given a beat grid. With the fastest tempo CDB stores, it
// ! bounds a grid to under 600,000 beats, however damaged the collection.
const maxGridSeconds = 15 * 60 * 60

// ! grid is the beat grid the grid markers give at the entry's tempo, from the start of the track to its
// ! end. Each marker is a downbeat and starts the grid again from there. A marker more than a bar
// ! before the start or after the end is ignored.
func (im *builder) grid(e Entry) ([]cdb.Beat, error) {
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

// ! bestRanking is five stars.
const bestRanking = 255

// ! lossy are the formats whose bitrate can't be above a CD's 1411 kbps. Traktor writes 2822 kbps
// ! for many AAC files.
var lossy = []string{".aac", ".m4a", ".mp3", ".mp4", ".ogg", ".opus", ".wma"}

const cdKbps = 1411

func bitrate(e Entry) *int64 {
	kbps := convert.Positive((e.Bitrate + 500) / 1000)
	if kbps != nil && *kbps > cdKbps && slices.Contains(lossy, strings.ToLower(path.Ext(e.Location.File))) {
		return nil
	}
	return kbps
}

func bpm100(bpm float64) *int64 {
	if !finite(bpm) || bpm*100 > math.MaxInt32 {
		return nil
	}
	return convert.Positive(int64(math.Round(bpm * 100)))
}

func duration(seconds float64) *int64 {
	if !finite(seconds) || seconds > math.MaxInt32 {
		return nil
	}
	return convert.Positive(int64(math.Round(seconds)))
}

func finite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func ms(t float64) int64 {
	return max(0, int64(math.Round(min(t, math.MaxInt32))))
}

func (im *builder) playlists(nodes []Node, parent *string, folder string) {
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
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, cp)
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, entries...)
		if n.Kind == NodeFolder {
			im.playlists(n.Children, &cp.Uuid, name)
		}
	}
}

// ! releaseDay leaves out January 1, which Traktor writes for a release it knows only the year of.
func releaseDay(t time.Time) *cdb.Time {
	if t.IsZero() || t.Month() == time.January && t.Day() == 1 {
		return nil
	}
	return convert.Timestamp(t)
}

func year(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	return convert.Positive(int64(t.Year()))
}
