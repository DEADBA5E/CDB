package onelib

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"strings"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
)

func Import(ctx context.Context, db *sql.DB, root string) (cdb.Catalog, error) {
	if err := cdb.CheckWritable(ctx, db); err != nil {
		return cdb.Catalog{}, errors.Wrap(err, "onelib")
	}
	t, err := ReadFile(ctx, filepath.Join(root, LibraryPath))
	if err != nil {
		return cdb.Catalog{}, err
	}
	lib, err := ToCDB(t, os.DirFS(root))
	if err != nil {
		return cdb.Catalog{}, err
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return cdb.Catalog{}, err
	}
	return lib.Catalogs[0], nil
}

type importer struct {
	albums         map[int64]cdb.Album
	analyses       map[string]string
	artistNames    map[string]*string
	artists        map[int64]cdb.Artist
	catalog        string
	catalogTracks  map[int64]string
	cueIndex       map[string]int64
	files          fs.FS
	lib            cdb.Library
	names          map[string]map[int64]*string
	trackByContent map[int64]string
	tracks         map[string]cdb.Track
}

func ToCDB(t Tables, files fs.FS) (cdb.Library, error) {
	im := &importer{
		albums:         map[int64]cdb.Album{},
		analyses:       map[string]string{},
		artistNames:    map[string]*string{},
		artists:        map[int64]cdb.Artist{},
		catalog:        cdb.NewUUID(),
		catalogTracks:  map[int64]string{},
		cueIndex:       map[string]int64{},
		files:          files,
		names:          map[string]map[int64]*string{},
		trackByContent: map[int64]string{},
		tracks:         map[string]cdb.Track{},
	}
	for table, col := range map[string]string{"color": "name", "genre": "name", "image": "path", "key": "name", "label": "name"} {
		im.names[table] = map[int64]*string{}
		for _, r := range rows(t, table) {
			im.names[table][id(r[table+"_id"])] = str(r[col])
		}
	}
	catalog := cdb.Catalog{Kind: CatalogKind, Uuid: im.catalog}
	for _, r := range rows(t, "property") {
		catalog.Name = text(r["deviceName"])
	}
	im.lib.Catalogs = []cdb.Catalog{catalog}
	for _, r := range rows(t, "artist") {
		a := cdb.Artist{Name: str(r["name"]), Uuid: cdb.NewUUID()}
		im.artists[id(r["artist_id"])] = a
		im.artistNames[a.Uuid] = a.Name
		im.lib.Artists = append(im.lib.Artists, a)
	}
	for _, r := range rows(t, "album") {
		a := cdb.Album{Name: str(r["name"]), Uuid: cdb.NewUUID()}
		if artist, ok := im.artist(r["artist_id"]); ok {
			a.ArtistUuid = &artist.Uuid
		}
		im.albums[id(r["album_id"])] = a
		im.lib.Albums = append(im.lib.Albums, a)
	}
	for _, r := range rows(t, "content") {
		if err := im.content(r); err != nil {
			return im.lib, err
		}
	}
	if err := im.cues(t); err != nil {
		return im.lib, err
	}
	return im.lib, im.playlists(t)
}

func rows(t Tables, name string) []Row {
	if tab := t.Tables[name]; tab != nil {
		return tab.Rows
	}
	return nil
}

func (im *importer) name(table string, v any) *string {
	if id(v) == 0 {
		return nil
	}
	return im.names[table][id(v)]
}

func (im *importer) artist(v any) (cdb.Artist, bool) {
	a, ok := im.artists[id(v)]
	return a, ok && id(v) != 0
}

func (im *importer) artistUUID(v any) *string {
	if a, ok := im.artist(v); ok {
		return &a.Uuid
	}
	return nil
}

func (im *importer) artistName(v any) *string {
	if a, ok := im.artist(v); ok {
		return a.Name
	}
	return nil
}

func (im *importer) content(r Row) error {
	trackUUID := cdb.NewUUID()
	contentID := id(r["content_id"])
	im.trackByContent[contentID] = trackUUID
	var filePath, fileName *string
	if p := text(r["path"]); p != nil {
		filePath, fileName = ptr(libraryPath(*p)), ptr(path.Base(*p))
	}
	var album, albumArtist, albumUUID *string
	if a, ok := im.albums[id(r["album_id"])]; ok && id(r["album_id"]) != 0 {
		album, albumUUID = a.Name, &a.Uuid
		if a.ArtistUuid != nil {
			albumArtist = im.artistNames[*a.ArtistUuid]
		}
	}
	key := camelot(im.name("key", r["key_id"]))
	track := cdb.Track{
		AddedAt:            date(r["dateAdded"]),
		AlbumUuid:          albumUUID,
		ArtistUuid:         im.artistUUID(r["artist_id_artist"]),
		Bitrate:            num(r["bitrate"]),
		Bpm100:             num(r["bpmx100"]),
		Color:              im.name("color", r["color_id"]),
		Comment:            text(r["djComment"]),
		ComposerUuid:       im.artistUUID(r["artist_id_composer"]),
		DiscNumber:         num(r["discNo"]),
		Duration:           num(r["length"]),
		FileName:           fileName,
		FilePath:           filePath,
		FileSize:           num(r["fileSize"]),
		Genre:              im.name("genre", r["genre_id"]),
		Isrc:               text(r["isrc"]),
		Key:                key,
		MixName:            text(r["subtitle"]),
		OriginalArtistUuid: im.artistUUID(r["artist_id_originalArtist"]),
		PlayCount:          num(r["djPlayCount"]),
		Rating:             num(r["rating"]),
		RecordLabel:        im.name("label", r["label_id"]),
		ReleasedAt:         date(r["releaseDate"]),
		RemixerUuid:        im.artistUUID(r["artist_id_remixer"]),
		SampleDepth:        num(r["bitDepth"]),
		SampleRate:         num(r["samplingRate"]),
		Title:              text(r["title"]),
		TrackNumber:        num(r["trackNo"]),
		Uuid:               trackUUID,
		Year:               num(r["releaseYear"]),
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
		Album:          album,
		AlbumArtist:    albumArtist,
		Artist:         im.artistName(r["artist_id_artist"]),
		Bitrate:        track.Bitrate,
		Bpm100:         track.Bpm100,
		CatalogUuid:    im.catalog,
		Color:          track.Color,
		Comment:        track.Comment,
		Composer:       im.artistName(r["artist_id_composer"]),
		DiscNumber:     track.DiscNumber,
		Duration:       track.Duration,
		ExternalIds:    ptr(string(external)),
		FileName:       fileName,
		FilePath:       text(r["path"]),
		FileSize:       track.FileSize,
		Genre:          track.Genre,
		Isrc:           track.Isrc,
		Key:            key,
		MixName:        track.MixName,
		OriginalArtist: im.artistName(r["artist_id_originalArtist"]),
		PlayCount:      track.PlayCount,
		Provider:       Provider,
		Rating:         track.Rating,
		RecordLabel:    track.RecordLabel,
		ReleasedAt:     track.ReleasedAt,
		Remixer:        im.artistName(r["artist_id_remixer"]),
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
		im.analysis(trackUUID, libraryPath(*p), track.Bpm100, key)
	}
	if img := im.name("image", r["image_id"]); img != nil {
		im.artwork(trackUUID, libraryPath(*img))
	}
	return nil
}

func (im *importer) analysis(trackUUID, dat string, bpm *int64, key *string) string {
	if uuid, ok := im.analyses[trackUUID]; ok {
		return uuid
	}
	a := cdb.Analysis{Bpm100: bpm, Key: key, Provider: ptr(Provider), Selected: 1, TrackUuid: trackUUID, Uuid: cdb.NewUUID()}
	im.analyses[trackUUID] = a.Uuid
	im.lib.Analyses = append(im.lib.Analyses, a)
	if dat == "" {
		return a.Uuid
	}
	for ext, p := range anlzPaths(dat) {
		data := readFile(im.files, p)
		if data == nil {
			continue
		}
		im.lib.AnalysisFiles = append(im.lib.AnalysisFiles, cdb.AnalysisFile{AnalysisUuid: a.Uuid, Data: data, Kind: ext, Path: &p, Sha256: sha(data)})
	}
	return a.Uuid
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

func (im *importer) artwork(trackUUID, p string) {
	for i, f := range []struct {
		kind string
		path string
	}{{kind: artworkKind, path: p}, {kind: thumbnailKind, path: thumbnailPath(p)}} {
		data := readFile(im.files, f.path)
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
}

func (im *importer) cues(t Tables) error {
	for _, r := range rows(t, "cue") {
		trackUUID, ok := im.trackByContent[id(r["content_id"])]
		if !ok {
			return errors.Newf("onelib: cue %d: no content %d", id(r["cue_id"]), id(r["content_id"]))
		}
		track := im.tracks[trackUUID]
		analysis := im.analysis(trackUUID, "", track.Bpm100, track.Key)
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
	return nil
}

func ms(v any) *int64 {
	if us := num(v); us != nil {
		return ptr(*us / 1000)
	}
	return nil
}

func (im *importer) playlists(t Tables) error {
	uuids := map[int64]string{}
	for _, r := range rows(t, "playlist") {
		uuids[id(r["playlist_id"])] = cdb.NewUUID()
	}
	for _, r := range rows(t, "playlist") {
		p := cdb.CatalogPlaylist{CatalogUuid: im.catalog, Kind: "playlist", Name: *orEmpty(str(r["name"])), Position: id(r["sequenceNo"]), Uuid: uuids[id(r["playlist_id"])]}
		if id(r["attribute"]) == 1 {
			p.Kind = "folder"
		}
		if parent := id(r["playlist_id_parent"]); parent != 0 {
			uuid, ok := uuids[parent]
			if !ok {
				return errors.Newf("onelib: playlist %d: no parent %d", id(r["playlist_id"]), parent)
			}
			p.ParentUuid = &uuid
		}
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, p)
	}
	for _, r := range rows(t, "playlist_content") {
		list, ok := uuids[id(r["playlist_id"])]
		if !ok {
			return errors.Newf("onelib: playlist_content: no playlist %d", id(r["playlist_id"]))
		}
		ct, ok := im.catalogTracks[id(r["content_id"])]
		if !ok {
			return errors.Newf("onelib: playlist_content: no content %d", id(r["content_id"]))
		}
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, cdb.CatalogPlaylistTrack{CatalogTrackUuid: ct, CatalogUuid: im.catalog, PlaylistUuid: list, Position: id(r["sequenceNo"])})
	}
	return nil
}

func orEmpty(s *string) *string {
	if s == nil {
		return ptr("")
	}
	return s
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
