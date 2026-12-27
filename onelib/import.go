package onelib

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/convert"
	"github.com/DEADBA5E/CDB/internal/drive"
)

// ! folderAttribute marks a playlist that is a folder.
const folderAttribute = 1

// ! Source is the OneLibrary of the drive mounted at Root.
type Source struct{ Root string }

func (s Source) Read(ctx context.Context) (cdb.Library, importer.Report, error) {
	t, err := ReadFile(ctx, filepath.Join(s.Root, filepath.FromSlash(LibraryPath)))
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	lib, report, err := ToCDB(ctx, t, os.DirFS(s.Root))
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	return lib, report, drive.Locate(&lib, s.Root, LibraryPath, CatalogKind)
}

type album struct{ artist, name, uuid *string }

type builder struct {
	albums         map[int64]album
	analyses       map[string]string
	artists        map[int64]*string
	catalog        string
	catalogTracks  map[int64]string
	cueIndex       map[string]int64
	entities       *convert.Entities
	files          fs.FS
	lib            cdb.Library
	names          map[string]map[int64]*string
	report         importer.Report
	trackByContent map[int64]string
	tracks         map[string]cdb.Track
}

// ! ToCDB turns a drive's tables into a library, with the artwork and analysis files among the drive's files. The tables
// ! can come from an export.pdb too. Rows that refer to a missing one are left out and reported.
func ToCDB(ctx context.Context, t Tables, files fs.FS) (cdb.Library, importer.Report, error) {
	im := &builder{
		albums:         map[int64]album{},
		analyses:       map[string]string{},
		artists:        map[int64]*string{},
		catalog:        cdb.NewUUID(),
		catalogTracks:  map[int64]string{},
		cueIndex:       map[string]int64{},
		files:          files,
		names:          map[string]map[int64]*string{},
		trackByContent: map[int64]string{},
		tracks:         map[string]cdb.Track{},
	}
	im.entities = convert.NewEntities(&im.lib)
	for table, col := range map[string]string{"color": "name", "genre": "name", "image": "path", "key": "name", "label": "name"} {
		im.names[table] = map[int64]*string{}
		for _, r := range rows(t, table) {
			im.names[table][id(r[table+"_id"])] = text(r[col])
		}
	}
	catalog := cdb.Catalog{Kind: CatalogKind, Uuid: im.catalog}
	for _, r := range rows(t, "property") {
		catalog.Name = text(r["deviceName"])
	}
	im.lib.Catalogs = []cdb.Catalog{catalog}
	for _, r := range rows(t, "artist") {
		name := text(r["name"])
		im.artists[id(r["artist_id"])] = name
		im.entities.Artist(name)
	}
	for _, r := range rows(t, "album") {
		a := album{artist: im.artist(r["artist_id"]), name: text(r["name"])}
		a.uuid = im.entities.Album(a.name, a.artist, fmt.Sprint(id(r["album_id"])))
		im.albums[id(r["album_id"])] = a
	}
	for _, r := range rows(t, "content") {
		if err := ctx.Err(); err != nil {
			return im.lib, im.report, err
		}
		if err := im.content(r); err != nil {
			return im.lib, im.report, err
		}
	}
	im.cues(t)
	im.playlists(t)
	for _, r := range rows(t, "history") {
		im.report.Skipped.Add("play history", "play histories", *cmp.Or(text(r["name"]), new("(unnamed)")))
	}
	for _, r := range rows(t, "hotCueBankList") {
		im.report.Skipped.Add("hot cue bank", "hot cue banks", *cmp.Or(text(r["name"]), new("(unnamed)")))
	}
	tags := map[int64]string{}
	for _, r := range rows(t, "myTag") {
		tags[id(r["myTag_id"])] = convert.OrEmpty(text(r["name"]))
	}
	for _, r := range rows(t, "myTag_content") {
		if track, ok := im.trackByContent[id(r["content_id"])]; ok {
			im.report.Skipped.Add("My Tag of a track", "My Tags of tracks", fmt.Sprintf("%s: %s", convert.OrEmpty(im.tracks[track].Title), tags[id(r["myTag_id"])]))
		}
	}
	return im.lib, im.report, nil
}

func rows(t Tables, name string) []Row {
	if tab := t.Tables[name]; tab != nil {
		return tab.Rows
	}
	return nil
}

func (im *builder) name(table string, v any) *string {
	if id(v) == 0 {
		return nil
	}
	return im.names[table][id(v)]
}

func (im *builder) artist(v any) *string {
	if id(v) == 0 {
		return nil
	}
	return im.artists[id(v)]
}

func (im *builder) content(r Row) error {
	trackUUID := cdb.NewUUID()
	contentID := id(r["content_id"])
	if _, ok := im.trackByContent[contentID]; ok {
		im.report.Skipped.Add("duplicate", "duplicates", describe(r))
		return nil
	}
	im.trackByContent[contentID] = trackUUID
	var filePath, fileName *string
	if p := text(r["path"]); p != nil {
		filePath, fileName = ptr(libraryPath(*p)), ptr(path.Base(*p))
	}
	var in album
	if id(r["album_id"]) != 0 {
		in = im.albums[id(r["album_id"])]
	}
	artist, composer := im.artist(r["artist_id_artist"]), im.artist(r["artist_id_composer"])
	original, remixer := im.artist(r["artist_id_originalArtist"]), im.artist(r["artist_id_remixer"])
	key := camelot(im.name("key", r["key_id"]))
	track := cdb.Track{
		AddedAt:            date(r["dateAdded"]),
		AlbumUuid:          in.uuid,
		ArtistUuid:         im.entities.Artist(artist),
		Bitrate:            positive(r["bitrate"]),
		Bpm100:             positive(r["bpmx100"]),
		Color:              im.name("color", r["color_id"]),
		Comment:            text(r["djComment"]),
		ComposerUuid:       im.entities.Artist(composer),
		DiscNumber:         positive(r["discNo"]),
		Duration:           positive(r["length"]),
		FileName:           fileName,
		FilePath:           filePath,
		FileSize:           positive(r["fileSize"]),
		Genre:              im.name("genre", r["genre_id"]),
		Isrc:               text(r["isrc"]),
		Key:                key,
		MixName:            text(r["subtitle"]),
		OriginalArtistUuid: im.entities.Artist(original),
		PlayCount:          positive(r["djPlayCount"]),
		Rating:             rating(r["rating"]),
		RecordLabel:        im.name("label", r["label_id"]),
		ReleasedAt:         date(r["releaseDate"]),
		RemixerUuid:        im.entities.Artist(remixer),
		SampleDepth:        positive(r["bitDepth"]),
		SampleRate:         positive(r["samplingRate"]),
		Title:              text(r["title"]),
		TrackNumber:        positive(r["trackNo"]),
		Uuid:               trackUUID,
		Year:               positive(r["releaseYear"]),
	}
	im.lib.Tracks = append(im.lib.Tracks, track)
	im.tracks[trackUUID] = track
	ids := map[string]any{"content_id": contentID}
	if v := num(r["masterContentId"]); v != nil {
		ids["master_content_id"] = *v
	}
	external, err := json.Marshal(ids)
	if err != nil {
		return errors.Wrap(err, "onelib: external ids")
	}
	ct := cdb.CatalogTrack{
		AddedAt:        track.AddedAt,
		Album:          in.name,
		AlbumArtist:    in.artist,
		Artist:         artist,
		Bitrate:        track.Bitrate,
		Bpm100:         track.Bpm100,
		CatalogUuid:    im.catalog,
		Color:          track.Color,
		Comment:        track.Comment,
		Composer:       composer,
		DiscNumber:     track.DiscNumber,
		Duration:       track.Duration,
		ExternalIds:    ptr(string(external)),
		FileName:       fileName,
		FilePath:       filePath,
		FileSize:       track.FileSize,
		Genre:          track.Genre,
		Isrc:           track.Isrc,
		Key:            key,
		MixName:        track.MixName,
		OriginalArtist: original,
		PlayCount:      track.PlayCount,
		Provider:       Provider,
		Rating:         track.Rating,
		RecordLabel:    track.RecordLabel,
		ReleasedAt:     track.ReleasedAt,
		Remixer:        remixer,
		SampleDepth:    track.SampleDepth,
		SampleRate:     track.SampleRate,
		Title:          track.Title,
		TrackNumber:    track.TrackNumber,
		TrackUuid:      trackUUID,
		Uuid:           cdb.NewUUID(),
		Year:           track.Year,
	}
	im.catalogTracks[contentID] = ct.Uuid
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, ct)
	if p := text(r["analysisDataFilePath"]); p != nil {
		if err := im.analysisFiles(im.newAnalysis(trackUUID, track.Bpm100, key), libraryPath(*p)); err != nil {
			return err
		}
	}
	if img := im.name("image", r["image_id"]); img != nil {
		return im.artwork(trackUUID, libraryPath(*img))
	}
	return nil
}

func (im *builder) newAnalysis(trackUUID string, bpm *int64, key *string) string {
	a := cdb.Analysis{Bpm100: bpm, Key: key, Provider: ptr(Provider), Selected: 1, TrackUuid: trackUUID, Uuid: cdb.NewUUID()}
	im.analyses[trackUUID] = a.Uuid
	im.lib.Analyses = append(im.lib.Analyses, a)
	return a.Uuid
}

func (im *builder) analysisFiles(analysis, dat string) error {
	for ext, p := range anlzPaths(dat) {
		data, err := readFile(im.files, p)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		im.lib.AnalysisFiles = append(im.lib.AnalysisFiles, cdb.AnalysisFile{AnalysisUuid: analysis, Data: data, Kind: ext, Path: &p, Sha256: sha(data)})
	}
	return nil
}

func anlzPaths(dat string) iter.Seq2[string, string] {
	return func(yield func(ext, file string) bool) {
		for _, ext := range anlz.Exts {
			if !yield(ext, strings.TrimSuffix(dat, path.Ext(dat))+"."+ext) {
				return
			}
		}
	}
}

func (im *builder) artwork(trackUUID, p string) error {
	for i, f := range []struct {
		kind string
		path string
	}{{kind: artworkKind, path: p}, {kind: thumbnailKind, path: thumbnailPath(p)}} {
		data, err := readFile(im.files, f.path)
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		im.lib.ArtworkFiles = append(im.lib.ArtworkFiles, cdb.ArtworkFile{
			Data:      data,
			FileIndex: int64(i),
			Kind:      ptr(f.kind),
			Mime:      mime(f.path),
			Path:      ptr(f.path),
			Provider:  ptr(Provider),
			Sha256:    sha(data),
			TrackUuid: trackUUID,
		})
	}
	return nil
}

func (im *builder) cues(t Tables) {
	for _, r := range rows(t, "cue") {
		trackUUID, ok := im.trackByContent[id(r["content_id"])]
		if !ok {
			im.report.Skipped.Add("cue of no track", "cues of no track", fmt.Sprintf("cue %d", id(r["cue_id"])))
			continue
		}
		track := im.tracks[trackUUID]
		if in := num(r["inUsec"]); in == nil || *in < 0 {
			im.report.Skipped.Add("cue with no position", "cues with no position", convert.OrEmpty(track.Title))
			continue
		}
		analysis, ok := im.analyses[trackUUID]
		if !ok {
			analysis = im.newAnalysis(trackUUID, track.Bpm100, track.Key)
		}
		c := cdb.Cue{
			AnalysisUuid:    analysis,
			ColorID:         num(r["colorTableIndex"]),
			Comment:         text(r["cueComment"]),
			CueIndex:        im.cueIndex[analysis],
			Kind:            ptr(CueMemory),
			LoopDenominator: num(r["beatLoopDenominator"]),
			LoopNumerator:   num(r["beatLoopNumerator"]),
			Source:          ptr(Provider),
			TimeMs:          ms(r["inUsec"]),
		}
		if kind := id(r["kind"]); kind > 0 {
			c.ColorCode, c.ColorID, c.HotCue, c.Kind = c.ColorID, nil, &kind, ptr(CueHot)
		}
		if out := num(r["outUsec"]); out != nil && *out >= 0 {
			c.LoopTimeMs = ms(*out)
		}
		im.cueIndex[analysis]++
		im.lib.Cues = append(im.lib.Cues, c)
	}
	files := map[string][]cdb.AnalysisFile{}
	for _, f := range im.lib.AnalysisFiles {
		files[f.AnalysisUuid] = append(files[f.AnalysisUuid], f)
	}
	for _, a := range im.lib.Analyses {
		if im.cueIndex[a.Uuid] > 0 {
			continue
		}
		for _, c := range anlz.Cues(files[a.Uuid]) {
			c.AnalysisUuid = a.Uuid
			im.lib.Cues = append(im.lib.Cues, c)
		}
	}
}

func ms(v any) *int64 {
	if us := num(v); us != nil {
		return ptr(*us / 1000)
	}
	return nil
}

func (im *builder) playlists(t Tables) {
	lists := map[int64]*cdb.CatalogPlaylist{}
	var order []*cdb.CatalogPlaylist
	parents := map[*cdb.CatalogPlaylist]int64{}
	for _, r := range rows(t, "playlist") {
		p := &cdb.CatalogPlaylist{CatalogUuid: im.catalog, Kind: "playlist", Name: convert.OrEmpty(str(r["name"])), Position: id(r["sequenceNo"]), Uuid: cdb.NewUUID()}
		if _, ok := lists[id(r["playlist_id"])]; ok {
			im.report.Skipped.Add("repeated playlist", "repeated playlists", p.Name)
			continue
		}
		if id(r["attribute"]) == folderAttribute {
			p.Kind = "folder"
		}
		lists[id(r["playlist_id"])], parents[p] = p, id(r["playlist_id_parent"])
		order = append(order, p)
	}
	entries := slices.Clone(rows(t, "playlist_content"))
	slices.SortStableFunc(entries, func(a, b Row) int { return cmp.Compare(id(a["sequenceNo"]), id(b["sequenceNo"])) })
	size := map[string]int64{}
	for _, r := range entries {
		list, ct := lists[id(r["playlist_id"])], im.catalogTracks[id(r["content_id"])]
		if list == nil || list.Kind == "folder" || ct == "" {
			name := fmt.Sprintf("playlist %d", id(r["playlist_id"]))
			if list != nil {
				name = list.Name
			}
			im.report.Skipped.Add("playlist entry", "playlist entries", fmt.Sprintf("%s: track %d", name, id(r["content_id"])))
			continue
		}
		size[list.Uuid]++
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, cdb.CatalogPlaylistTrack{CatalogTrackUuid: ct, CatalogUuid: im.catalog, PlaylistUuid: list.Uuid, Position: size[list.Uuid]})
	}
	for _, p := range order {
		if parent := lists[parents[p]]; parent != nil && size[parent.Uuid] == 0 {
			p.ParentUuid = &parent.Uuid
		}
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, *p)
	}
	im.lib.CatalogPlaylists = convert.Tree(im.lib.CatalogPlaylists)
}

func positive(v any) *int64 { return convert.Positive(id(v)) }

// ! rating also takes the ratings out of 100 that CDB wrote to drives before 0.7.
func rating(v any) *int64 {
	const stars, percent = 5, 100
	if id(v) > stars {
		return convert.Rating(id(v), percent)
	}
	return convert.Rating(id(v), stars)
}

func describe(r Row) string {
	return convert.Describe("", convert.OrEmpty(text(r["title"])), convert.OrEmpty(text(r["path"])))
}

func camelot(name *string) *string {
	if name == nil {
		return nil
	}
	k, ok := cdb.KeyFromName(*name)
	if !ok {
		return nil
	}
	return &k
}
