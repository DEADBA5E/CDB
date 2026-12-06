package onelib

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
)

func Export(ctx context.Context, db cdb.DBTX, root string) error {
	lib, err := cdb.Load(ctx, db)
	if err != nil {
		return err
	}
	t, files, err := FromCDB(lib)
	if err != nil {
		return err
	}
	for p, data := range files {
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return errors.Newf("onelib: export: asset path %q leaves the device root", p)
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
	idCol string
	ids   map[string]int64
	key   func(Row) string
	make  func(id int64, key string) Row
	table *Table
	top   int64
}

func newInterner(table *Table, idCol string, key func(Row) string, make func(int64, string) Row) *interner {
	in := &interner{idCol: idCol, ids: map[string]int64{}, key: key, make: make, table: table}
	for _, r := range table.Rows {
		v := id(r[idCol])
		in.top = max(in.top, v)
		if _, ok := in.ids[key(r)]; !ok {
			in.ids[key(r)] = v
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
	in.table.Rows = append(in.table.Rows, in.make(in.top, *key))
	return in.top
}

func nameKey(col string) func(Row) string {
	return func(r Row) string {
		return *orEmpty(str(r[col]))
	}
}

type exporter struct {
	album  *interner
	artist *interner
	color  *interner
	genre  *interner
	image  *interner
	key    *interner
	label  *interner
	tables Tables
}

func (e *exporter) table(name string) *Table {
	t := e.tables.Tables[name]
	if t == nil {
		t = &Table{}
		e.tables.Tables[name] = t
	}
	return t
}

func FromCDB(lib cdb.Library) (Tables, map[string][]byte, error) {
	d, err := loadDefaults()
	if err != nil {
		return Tables{}, nil, err
	}
	e := &exporter{tables: Tables{Schema: d.Schema, Tables: map[string]*Table{}}}
	for name, s := range d.Tables {
		e.tables.Tables[name] = fromStored(s)
	}
	for _, m := range lib.Meta {
		name, ok := strings.CutPrefix(m.Key, metaPrefix)
		if !ok {
			continue
		}
		if m.Key == metaSchema {
			if err := decode([]byte(m.Value), &e.tables.Schema); err != nil {
				return Tables{}, nil, errors.Wrap(err, "onelib: schema")
			}
			continue
		}
		var s storedTable
		if err := decode([]byte(m.Value), &s); err != nil {
			return Tables{}, nil, errors.Wrapf(err, "onelib: %s", m.Key)
		}
		e.tables.Tables[name] = fromStored(s)
	}
	e.interners()
	files := map[string][]byte{}
	for _, a := range lib.Assets {
		if a.Data != nil {
			files[a.Path] = a.Data
		}
	}
	trackIDs, err := e.content(lib)
	if err != nil {
		return Tables{}, nil, err
	}
	cueIDs, err := e.cues(lib, trackIDs)
	if err != nil {
		return Tables{}, nil, err
	}
	if err := e.lists(lib, trackIDs, cueIDs); err != nil {
		return Tables{}, nil, err
	}
	e.property(len(lib.Tracks))
	e.recommended(trackIDs)
	return e.tables, files, nil
}

func (e *exporter) interners() {
	simple := func(table, col string, extra Row) *interner {
		return newInterner(e.table(table), table+"_id", nameKey(col), func(v int64, k string) Row {
			r := Row{table + "_id": v, col: k}
			for c, x := range extra {
				r[c] = x
			}
			return r
		})
	}
	e.artist = simple("artist", "name", Row{"nameForSearch": ""})
	e.color = simple("color", "name", nil)
	e.genre = simple("genre", "name", nil)
	e.image = simple("image", "path", nil)
	e.key = simple("key", "name", nil)
	e.label = simple("label", "name", nil)
	artistNames := map[int64]string{}
	for _, r := range e.table("artist").Rows {
		artistNames[id(r["artist_id"])] = *orEmpty(str(r["name"]))
	}
	e.album = newInterner(e.table("album"), "album_id", func(r Row) string {
		return *orEmpty(str(r["name"])) + "\x00" + artistNames[id(r["artist_id"])]
	}, func(v int64, k string) Row {
		name, artist, _ := strings.Cut(k, "\x00")
		var artistID any
		if artist != "" {
			artistID = e.artist.id(&artist)
		}
		return Row{"album_id": v, "artist_id": artistID, "image_id": nil, "isComplation": int64(0), "name": name, "nameForSearch": ""}
	})
}

func (e *exporter) albumID(t cdb.Track) any {
	if t.Album == nil {
		return nil
	}
	k := *t.Album + "\x00" + *orEmpty(t.AlbumArtist)
	return e.album.id(&k)
}

func (e *exporter) content(lib cdb.Library) (map[string]int64, error) {
	residuals := make([]Row, len(lib.Tracks))
	for i, t := range lib.Tracks {
		r, err := readResidual(t.Ext)
		if err != nil {
			return nil, errors.Wrapf(err, "onelib: track %s", t.Uuid)
		}
		residuals[i] = r
	}
	ids := assignIDs(len(lib.Tracks), pinFrom(residuals, "content_id"))
	anlz := map[string]string{}
	selected := map[string]bool{}
	for _, a := range lib.Analyses {
		if a.Selected == 1 {
			selected[a.Uuid] = true
		}
	}
	artwork := map[string]string{}
	for _, a := range lib.Assets {
		switch {
		case a.Kind == cdb.AssetANLZ && a.TrackUuid != nil && a.AnalysisUuid != nil && selected[*a.AnalysisUuid] && path.Ext(a.Path) == ".DAT":
			anlz[*a.TrackUuid] = devicePath(a.Path)
		case a.Kind == cdb.AssetArtwork && a.TrackUuid != nil && artwork[*a.TrackUuid] == "":
			artwork[*a.TrackUuid] = devicePath(a.Path)
		}
	}
	trackIDs := map[string]int64{}
	table := e.table("content")
	for i, t := range lib.Tracks {
		trackIDs[t.Uuid] = ids[i]
		r := e.track(t, ids[i])
		if p, ok := anlz[t.Uuid]; ok {
			r["analysisDataFilePath"] = p
		}
		if p, ok := artwork[t.Uuid]; ok {
			r["image_id"] = e.image.id(&p)
		}
		for c, v := range residuals[i] {
			r[c] = v
		}
		table.Rows = append(table.Rows, r)
	}
	return trackIDs, nil
}

func (e *exporter) track(t cdb.Track, contentID int64) Row {
	var filePath, fileName any
	var ft int64
	if t.FilePath != nil {
		filePath, fileName, ft = devicePath(*t.FilePath), path.Base(*t.FilePath), fileType(*t.FilePath)
	}
	color := e.color.id(t.Color)
	if color == nil {
		color = int64(0)
	}
	return Row{
		"album_id":                 e.albumID(t),
		"artist_id_artist":         e.artist.id(t.Artist),
		"artist_id_composer":       e.artist.id(t.Composer),
		"artist_id_lyricist":       e.artist.id(t.Lyricist),
		"artist_id_originalArtist": e.artist.id(t.OriginalArtist),
		"artist_id_remixer":        e.artist.id(t.Remixer),
		"bitDepth":                 val(t.SampleDepth),
		"bitrate":                  val(t.Bitrate),
		"bpmx100":                  val(t.Tempo),
		"color_id":                 color,
		"content_id":               contentID,
		"dateAdded":                formatDate(t.AddedAt),
		"dateCreated":              formatDate(t.CreatedAt),
		"discNo":                   val(t.DiscNumber),
		"djComment":                val(t.Comment),
		"djPlayCount":              val(t.PlayCount),
		"fileName":                 fileName,
		"fileSize":                 val(t.FileSize),
		"fileType":                 ft,
		"genre_id":                 e.genre.id(t.Genre),
		"hasModified":              int64(0),
		"isHotCueAutoLoadOn":       int64(1),
		"isKuvoDeliverStatusOn":    int64(1),
		"isrc":                     val(t.Isrc),
		"key_id":                   e.key.id(keyName(t.Key)),
		"kuvoDeliveryComment":      "",
		"label_id":                 e.label.id(t.Label),
		"length":                   val(t.Duration),
		"path":                     filePath,
		"rating":                   val(t.Rating),
		"releaseDate":              val(t.ReleaseDate),
		"releaseYear":              val(t.Year),
		"samplingRate":             val(t.SampleRate),
		"subtitle":                 val(t.MixName),
		"title":                    val(t.Title),
		"titleForSearch":           nil,
		"trackNo":                  val(t.TrackNumber),
	}
}

func (e *exporter) cues(lib cdb.Library, trackIDs map[string]int64) (map[string]int64, error) {
	residuals := make([]Row, len(lib.Cues))
	for i, c := range lib.Cues {
		r, err := readResidual(c.Ext)
		if err != nil {
			return nil, errors.Wrapf(err, "onelib: cue %s", c.Uuid)
		}
		residuals[i] = r
	}
	ids := assignIDs(len(lib.Cues), pinFrom(residuals, "cue_id"))
	cueIDs := map[string]int64{}
	table := e.table("cue")
	for i, c := range lib.Cues {
		cueIDs[c.Uuid] = ids[i]
		r := Row{
			"beatLoopDenominator": val(c.LoopDenominator),
			"beatLoopNumerator":   val(c.LoopNumerator),
			"colorTableIndex":     val(c.Color),
			"content_id":          trackIDs[c.TrackUuid],
			"cueComment":          val(c.Comment),
			"cue_id":              ids[i],
			"inUsec":              val(c.StartUs),
			"isActiveLoop":        val(c.ActiveLoop),
			"kind":                rekordboxCueKind(c.Kind),
			"outUsec":             val(c.EndUs),
		}
		for col, v := range residuals[i] {
			r[col] = v
		}
		table.Rows = append(table.Rows, r)
	}
	return cueIDs, nil
}

func (e *exporter) lists(lib cdb.Library, trackIDs, cueIDs map[string]int64) error {
	listIDs := map[string]int64{}
	kinds := map[string]listTable{}
	for _, l := range listTables {
		kinds[l.kind] = l
		var playlists []cdb.Playlist
		var residuals []Row
		for _, p := range lib.Playlists {
			if p.Kind != l.kind {
				continue
			}
			r, err := readResidual(p.Ext)
			if err != nil {
				return errors.Wrapf(err, "onelib: playlist %s", p.Uuid)
			}
			playlists = append(playlists, p)
			residuals = append(residuals, r)
		}
		ids := assignIDs(len(playlists), pinFrom(residuals, l.id))
		for i, p := range playlists {
			listIDs[p.Uuid] = ids[i]
		}
		table := e.table(l.table)
		for i, p := range playlists {
			var parent int64
			if p.ParentUuid != nil {
				parent = listIDs[*p.ParentUuid]
			}
			r := Row{"attribute": p.Folder, "name": val(p.Name), "sequenceNo": p.Position, l.id: ids[i], l.parent: parent}
			if l.table == "playlist" || l.table == "hotCueBankList" {
				r["image_id"] = nil
			}
			for c, v := range residuals[i] {
				r[c] = v
			}
			table.Rows = append(table.Rows, r)
		}
	}
	kindOf := map[string]string{}
	for _, p := range lib.Playlists {
		kindOf[p.Uuid] = p.Kind
	}
	for _, item := range lib.PlaylistItems {
		l, ok := kinds[kindOf[item.PlaylistUuid]]
		if !ok {
			return errors.Newf("onelib: playlist item: no playlist %s", item.PlaylistUuid)
		}
		r := Row{l.itemList: listIDs[item.PlaylistUuid]}
		if l.sequenced {
			r["sequenceNo"] = item.Position
		}
		switch {
		case item.TrackUuid != nil && l.itemRef == "content_id":
			r[l.itemRef] = trackIDs[*item.TrackUuid]
		case item.CueUuid != nil && l.itemRef == "cue_id":
			r[l.itemRef] = cueIDs[*item.CueUuid]
		default:
			return errors.Newf("onelib: %s item %d: wrong reference for %s", item.PlaylistUuid, item.Position, l.items)
		}
		e.table(l.items).Rows = append(e.table(l.items).Rows, r)
	}
	return nil
}

func (e *exporter) property(n int) {
	t := e.table("property")
	if len(t.Rows) == 0 {
		t.Rows = append(t.Rows, Row{"backGroundColorType": int64(0), "createdDate": time.Now().UTC().Format(dateFormat), "dbVersion": "1000", "deviceName": "CDB", "myTagMasterDBID": nil})
	}
	for _, r := range t.Rows {
		r["numberOfContents"] = int64(n)
	}
}

func (e *exporter) recommended(trackIDs map[string]int64) {
	for _, r := range e.table("recommendedLike").Rows {
		for _, c := range []string{"content_id_1", "content_id_2"} {
			if s := str(r[c]); s != nil {
				if v, ok := trackIDs[*s]; ok {
					r[c] = v
				}
			}
		}
	}
}

func keyName(camelot *string) *string {
	if camelot == nil {
		return nil
	}
	name, ok := cdb.KeyName(*camelot)
	if !ok {
		return camelot
	}
	return &name
}

func rekordboxCueKind(kind string) int64 {
	k, _ := cdb.RekordboxCueKind(kind)
	return k
}
