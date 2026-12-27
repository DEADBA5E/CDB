package onelib

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/internal/artwork"
)

const coversPerFolder = 100

func Export(ctx context.Context, db cdb.DBTX, catalogUUID, root string) error {
	lib, err := cdb.Load(ctx, db)
	if err != nil {
		return err
	}
	t, files, err := FromCDB(lib, catalogUUID)
	if err != nil {
		return err
	}
	for p, data := range files {
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return errors.Newf("onelib: export: path %q leaves the device root", p)
		}
		dst := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return errors.Wrap(err, "onelib: export")
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return errors.Wrap(err, "onelib: export")
		}
	}
	return WriteFile(ctx, filepath.Join(root, LibraryPath), t)
}

type interner struct {
	col   string
	idCol string
	ids   map[string]int64
	table *Table
	top   int64
}

func newInterner(table *Table, name, col string) *interner {
	in := &interner{col: col, idCol: name + "_id", ids: map[string]int64{}, table: table}
	for _, r := range table.Rows {
		v := id(r[in.idCol])
		in.top = max(in.top, v)
		if s := str(r[col]); s != nil {
			in.ids[*s] = v
		}
	}
	return in
}

func (in *interner) id(key *string) any {
	if key == nil {
		return nil
	}
	if v, ok := in.ids[*key]; ok {
		return v
	}
	in.top++
	in.ids[*key] = in.top
	in.table.Rows = append(in.table.Rows, Row{in.idCol: in.top, in.col: *key})
	return in.top
}

type exporter struct {
	albums         map[string]int64
	analysisFiles  map[string][]cdb.AnalysisFile
	artists        map[string]int64
	artworkFiles   map[string][]cdb.ArtworkFile
	catalog        *cdb.Catalog
	color          *interner
	content        map[string]int64
	covers         map[string]*string
	cuesByAnalysis map[string][]cdb.Cue
	files          map[string][]byte
	genre          *interner
	image          *interner
	key            *interner
	label          *interner
	lastCover      int
	lib            cdb.Library
	master         map[string]any
	selected       map[string]string
	tables         Tables
	taken          map[string]bool
	trackIDs       map[string]int64
	tracks         []cdb.Track
}

func (e *exporter) table(name string) *Table {
	t := e.tables.Tables[name]
	if t == nil {
		t = &Table{}
		e.tables.Tables[name] = t
	}
	return t
}

func FromCDB(lib cdb.Library, catalogUUID string) (Tables, map[string][]byte, error) {
	d, err := loadDefaults()
	if err != nil {
		return Tables{}, nil, err
	}
	e := &exporter{
		albums:         map[string]int64{},
		analysisFiles:  map[string][]cdb.AnalysisFile{},
		artists:        map[string]int64{},
		artworkFiles:   map[string][]cdb.ArtworkFile{},
		content:        map[string]int64{},
		covers:         map[string]*string{},
		cuesByAnalysis: map[string][]cdb.Cue{},
		files:          map[string][]byte{},
		lib:            lib,
		master:         map[string]any{},
		selected:       map[string]string{},
		tables:         Tables{Schema: d.Schema, Tables: map[string]*Table{}},
		taken:          map[string]bool{},
		trackIDs:       map[string]int64{},
	}
	for name, s := range d.Tables {
		e.tables.Tables[name] = fromStored(s)
	}
	for i, c := range lib.Catalogs {
		if c.Uuid == catalogUUID {
			e.catalog = &lib.Catalogs[i]
		}
	}
	if catalogUUID != "" && e.catalog == nil {
		return Tables{}, nil, errors.Newf("onelib: no catalog %s", catalogUUID)
	}
	e.index()
	e.selectTracks()
	e.color = newInterner(e.table("color"), "color", "name")
	e.genre = newInterner(e.table("genre"), "genre", "name")
	e.image = newInterner(e.table("image"), "image", "path")
	e.key = newInterner(e.table("key"), "key", "name")
	e.label = newInterner(e.table("label"), "label", "name")
	e.entities()
	e.contents()
	e.cues()
	e.playlists()
	e.property()
	return e.tables, e.files, nil
}

func (e *exporter) selectTracks() {
	selected := map[string]cdb.Analysis{}
	for _, a := range e.lib.Analyses {
		if a.Selected == 1 {
			selected[a.TrackUuid] = a
		}
	}
	byUUID, tracks := map[string]cdb.Track{}, make([]cdb.Track, len(e.lib.Tracks))
	for i, t := range e.lib.Tracks {
		tracks[i] = t.Analyzed(selected[t.Uuid])
		byUUID[t.Uuid] = tracks[i]
	}
	if e.catalog == nil {
		e.tracks = tracks
	} else {
		seen := map[string]bool{}
		for _, ct := range e.lib.CatalogTracks {
			if ct.CatalogUuid == e.catalog.Uuid && !seen[ct.TrackUuid] {
				seen[ct.TrackUuid] = true
				e.tracks = append(e.tracks, byUUID[ct.TrackUuid])
			}
		}
	}
	for i, t := range e.tracks {
		e.trackIDs[t.Uuid] = int64(i + 1)
	}
	for _, ct := range e.lib.CatalogTracks {
		v, ok := e.trackIDs[ct.TrackUuid]
		if !ok {
			continue
		}
		e.content[ct.Uuid] = v
		var ids struct {
			MasterContentID *int64 `json:"master_content_id"`
		}
		if ct.ExternalIds != nil && json.Unmarshal([]byte(*ct.ExternalIds), &ids) == nil && ids.MasterContentID != nil && (e.catalog == nil || ct.CatalogUuid == e.catalog.Uuid) {
			e.master[ct.TrackUuid] = *ids.MasterContentID
		}
	}
}

func (e *exporter) entities() {
	wantArtists, wantAlbums := map[string]bool{}, map[string]bool{}
	for _, t := range e.tracks {
		for _, u := range []*string{t.ArtistUuid, t.ComposerUuid, t.OriginalArtistUuid, t.RemixerUuid} {
			if u != nil {
				wantArtists[*u] = true
			}
		}
		if t.AlbumUuid != nil {
			wantAlbums[*t.AlbumUuid] = true
		}
	}
	for _, a := range e.lib.Albums {
		if wantAlbums[a.Uuid] && a.ArtistUuid != nil {
			wantArtists[*a.ArtistUuid] = true
		}
	}
	for _, a := range e.lib.Artists {
		if wantArtists[a.Uuid] {
			e.artists[a.Uuid] = int64(len(e.artists) + 1)
			e.table("artist").Rows = append(e.table("artist").Rows, Row{"artist_id": e.artists[a.Uuid], "name": val(a.Name), "nameForSearch": nil})
		}
	}
	for _, a := range e.lib.Albums {
		if !wantAlbums[a.Uuid] {
			continue
		}
		e.albums[a.Uuid] = int64(len(e.albums) + 1)
		e.table("album").Rows = append(e.table("album").Rows, Row{"album_id": e.albums[a.Uuid], "artist_id": e.artistID(a.ArtistUuid), "image_id": nil, "isComplation": int64(0), "name": val(a.Name), "nameForSearch": nil})
	}
}

func (e *exporter) artistID(uuid *string) any {
	if uuid == nil {
		return nil
	}
	if v, ok := e.artists[*uuid]; ok {
		return v
	}
	return nil
}

func (e *exporter) albumID(uuid *string) any {
	if uuid == nil {
		return nil
	}
	if v, ok := e.albums[*uuid]; ok {
		return v
	}
	return nil
}

func (e *exporter) index() {
	for _, a := range e.lib.Analyses {
		if a.Selected == 1 {
			e.selected[a.TrackUuid] = a.Uuid
		}
	}
	for _, f := range e.lib.AnalysisFiles {
		e.analysisFiles[f.AnalysisUuid] = append(e.analysisFiles[f.AnalysisUuid], f)
	}
	for _, f := range e.lib.ArtworkFiles {
		e.artworkFiles[f.TrackUuid] = append(e.artworkFiles[f.TrackUuid], f)
		if f.Path != nil {
			e.taken[*f.Path] = true
		}
	}
	for _, c := range e.lib.Cues {
		e.cuesByAnalysis[c.AnalysisUuid] = append(e.cuesByAnalysis[c.AnalysisUuid], c)
	}
}

func (e *exporter) contents() {
	for _, t := range e.tracks {
		var filePath, fileName any
		var ft int64
		if t.FilePath != nil {
			filePath, fileName, ft = devicePath(*t.FilePath), path.Base(*t.FilePath), fileType(*t.FilePath)
		}
		color := e.color.id(t.Color)
		if color == nil {
			color = int64(0)
		}
		r := Row{
			"album_id":                 e.albumID(t.AlbumUuid),
			"analysisDataFilePath":     nil,
			"artist_id_artist":         e.artistID(t.ArtistUuid),
			"artist_id_composer":       e.artistID(t.ComposerUuid),
			"artist_id_lyricist":       nil,
			"artist_id_originalArtist": e.artistID(t.OriginalArtistUuid),
			"artist_id_remixer":        e.artistID(t.RemixerUuid),
			"bitDepth":                 id(val(t.SampleDepth)),
			"bitrate":                  id(val(t.Bitrate)),
			"bpmx100":                  id(val(t.Bpm100)),
			"color_id":                 color,
			"content_id":               e.trackIDs[t.Uuid],
			"dateAdded":                formatDate(t.AddedAt),
			"dateCreated":              formatDate(t.AddedAt),
			"discNo":                   id(val(t.DiscNumber)),
			"djComment":                val(t.Comment),
			"djPlayCount":              id(val(t.PlayCount)),
			"fileName":                 fileName,
			"fileSize":                 id(val(t.FileSize)),
			"fileType":                 ft,
			"genre_id":                 e.genre.id(t.Genre),
			"hasModified":              int64(0),
			"image_id":                 nil,
			"isHotCueAutoLoadOn":       int64(1),
			"isKuvoDeliverStatusOn":    int64(1),
			"isrc":                     orBlank(t.Isrc),
			"key_id":                   e.key.id(keyName(t.Key)),
			"kuvoDeliveryComment":      "",
			"label_id":                 e.label.id(t.RecordLabel),
			"length":                   id(val(t.Duration)),
			"masterContentId":          e.master[t.Uuid],
			"path":                     filePath,
			"rating":                   cdb.Stars(t.Rating),
			"releaseDate":              orBlank(formatDay(t.ReleasedAt)),
			"releaseYear":              id(val(t.Year)),
			"samplingRate":             id(val(t.SampleRate)),
			"subtitle":                 orBlank(t.MixName),
			"title":                    val(t.Title),
			"titleForSearch":           nil,
			"trackNo":                  id(val(t.TrackNumber)),
		}
		for _, f := range e.analysisFiles[e.selected[t.Uuid]] {
			if f.Path == nil {
				continue
			}
			if len(f.Data) > 0 {
				e.files[*f.Path] = f.Data
			}
			if f.Kind == "DAT" {
				r["analysisDataFilePath"] = devicePath(*f.Path)
			}
		}
		r["image_id"] = e.image.id(e.artwork(e.artworkFiles[t.Uuid]))
		e.table("content").Rows = append(e.table("content").Rows, r)
	}
}

func (e *exporter) artwork(files []cdb.ArtworkFile) *string {
	var main *string
	for _, f := range files {
		if f.Path == nil {
			continue
		}
		if len(f.Data) > 0 {
			e.files[*f.Path] = f.Data
		}
		if f.FileIndex == 0 {
			main = ptr(devicePath(*f.Path))
		}
	}
	for _, f := range files {
		if main == nil && f.Path == nil && len(f.Data) > 0 {
			main = e.cover(f.Data)
		}
	}
	return main
}

// ! cover writes a picture that didn't come from a device in the two sizes players read. One that can't be
// ! read as a picture is left out.
func (e *exporter) cover(data []byte) *string {
	if p, ok := e.covers[string(data)]; ok {
		return p
	}
	var out *string
	small, err := artwork.Fit(data, artwork.Small)
	medium, mediumErr := artwork.Fit(data, artwork.Medium)
	if err == nil && mediumErr == nil {
		p := e.freeCover()
		e.files[p], e.files[thumbnailPath(p)] = small, medium
		out = ptr(devicePath(p))
	}
	e.covers[string(data)] = out
	return out
}

// ! freeCover uses the names of OneLibrary's covers. Those that start with a belong to export.pdb, which may be on
// ! the same device.
func (e *exporter) freeCover() string {
	for {
		e.lastCover++
		p := fmt.Sprintf("PIONEER/Artwork/%05d/b%d.jpg", (e.lastCover-1)/coversPerFolder+1, e.lastCover)
		if !e.taken[p] && !e.taken[thumbnailPath(p)] {
			return p
		}
	}
}

// ! cues leaves out those that the analysis files already have, as rekordbox does, so that an import reads them from
// ! there with their colors.
func (e *exporter) cues() {
	var n int64
	for _, t := range e.tracks {
		analysis := e.selected[t.Uuid]
		cues := e.cuesByAnalysis[analysis]
		if sameCues(cues, anlz.Cues(e.found(analysis))) {
			continue
		}
		for _, c := range cues {
			n++
			var kind int64
			color := val(c.ColorID)
			if c.HotCue != nil && *c.HotCue > 0 {
				color, kind = nil, *c.HotCue
				if slot := cdb.HotCueSlot(kind); slot > 0 {
					kind = cdb.HotCueNumber(slot)
				}
				if code := c.HotCueColor(); code > 0 {
					color = code
				}
			}
			out := int64(-1)
			if c.LoopTimeMs != nil {
				out = *c.LoopTimeMs * 1000
			}
			var in any
			if c.TimeMs != nil {
				in = *c.TimeMs * 1000
			}
			e.table("cue").Rows = append(e.table("cue").Rows, Row{
				"beatLoopDenominator": val(c.LoopDenominator),
				"beatLoopNumerator":   val(c.LoopNumerator),
				"colorTableIndex":     color,
				"content_id":          e.trackIDs[t.Uuid],
				"cueComment":          val(c.Comment),
				"cue_id":              n,
				"inUsec":              in,
				"isActiveLoop":        int64(0),
				"kind":                kind,
				"outUsec":             out,
			})
		}
	}
}

// ! found lists the analysis files that an import of the device will read for a track. Tracks may share a path, and then
// ! the last one's files are on the device.
func (e *exporter) found(analysis string) (out []cdb.AnalysisFile) {
	var dat *string
	for _, f := range e.analysisFiles[analysis] {
		if f.Kind == "DAT" && f.Path != nil {
			dat = f.Path
		}
	}
	if dat == nil {
		return nil
	}
	for ext, p := range anlzPaths(*dat) {
		out = append(out, cdb.AnalysisFile{Data: e.files[p], Kind: ext})
	}
	return out
}

func sameCues(a, b []cdb.Cue) bool {
	return slices.EqualFunc(a, b, func(x, y cdb.Cue) bool {
		y.AnalysisUuid = x.AnalysisUuid
		return reflect.DeepEqual(x, y)
	})
}

func (e *exporter) playlists() {
	if e.catalog == nil {
		return
	}
	ids := map[string]int64{}
	for _, p := range e.lib.CatalogPlaylists {
		if p.CatalogUuid == e.catalog.Uuid {
			ids[p.Uuid] = int64(len(ids) + 1)
		}
	}
	for _, p := range e.lib.CatalogPlaylists {
		if p.CatalogUuid != e.catalog.Uuid {
			continue
		}
		var parent, attribute int64
		if p.ParentUuid != nil {
			parent = ids[*p.ParentUuid]
		}
		if p.Kind == "folder" {
			attribute = 1
		}
		e.table("playlist").Rows = append(e.table("playlist").Rows, Row{"attribute": attribute, "image_id": nil, "name": p.Name, "playlist_id": ids[p.Uuid], "playlist_id_parent": parent, "sequenceNo": p.Position})
	}
	for _, pt := range e.lib.CatalogPlaylistTracks {
		list, ok := ids[pt.PlaylistUuid]
		if !ok {
			continue
		}
		content, ok := e.content[pt.CatalogTrackUuid]
		if !ok {
			continue
		}
		e.table("playlist_content").Rows = append(e.table("playlist_content").Rows, Row{"content_id": content, "playlist_id": list, "sequenceNo": pt.Position})
	}
}

func (e *exporter) property() {
	name := "CDB"
	if e.catalog != nil && e.catalog.Name != nil {
		name = *e.catalog.Name
	}
	e.table("property").Rows = []Row{{"backGroundColorType": int64(0), "createdDate": time.Now().UTC().Format(dateFormat), "dbVersion": "1000", "deviceName": name, "myTagMasterDBID": nil, "numberOfContents": int64(len(e.tracks))}}
}

func keyName(camelot *string) *string {
	if camelot == nil {
		return nil
	}
	name, ok := cdb.KeyName(*camelot)
	if !ok {
		return nil
	}
	return &name
}

func orBlank(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func formatDay(t *cdb.Time) *string {
	if t == nil {
		return nil
	}
	return ptr(t.UTC().Format(dateFormat))
}
