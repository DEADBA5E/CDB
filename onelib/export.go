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

type entry struct {
	residual Row
	track    cdb.Track
}

type exporter struct {
	album    *interner
	albumIDs map[string]int64
	artist   *interner
	artistID map[string]int64
	catalog  *string
	color    *interner
	entries  []entry
	genre    *interner
	image    *interner
	key      *interner
	label    *interner
	lib      cdb.Library
	tables   Tables
	trackIDs map[string]int64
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
	e := &exporter{albumIDs: map[string]int64{}, artistID: map[string]int64{}, lib: lib, tables: Tables{Schema: d.Schema, Tables: map[string]*Table{}}, trackIDs: map[string]int64{}}
	for name, s := range d.Tables {
		e.tables.Tables[name] = fromStored(s)
	}
	var ext catalogExt
	if catalogUUID != "" {
		e.catalog = &catalogUUID
		found := false
		for _, c := range lib.Catalogs {
			if c.Uuid == catalogUUID {
				found = true
				if _, err := cdb.ExtGet(c.Ext, ns, &ext); err != nil {
					return Tables{}, nil, err
				}
			}
		}
		if !found {
			return Tables{}, nil, errors.Newf("onelib: no catalog %s", catalogUUID)
		}
	}
	if len(ext.Schema) > 0 {
		e.tables.Schema = ext.Schema
	}
	for name, s := range ext.Tables {
		e.tables.Tables[name] = fromStored(normalizeStored(s))
	}
	if err := e.selectTracks(); err != nil {
		return Tables{}, nil, err
	}
	if err := e.entities(ext); err != nil {
		return Tables{}, nil, err
	}
	e.interners()
	files := e.content()
	cueIDs, err := e.cues()
	if err != nil {
		return Tables{}, nil, err
	}
	if err := e.lists(cueIDs); err != nil {
		return Tables{}, nil, err
	}
	e.property(len(e.entries))
	e.recommended()
	return e.tables, files, nil
}

func (e *exporter) selectTracks() error {
	tracks := map[string]cdb.Track{}
	for _, t := range e.lib.Tracks {
		tracks[t.Uuid] = t
	}
	if e.catalog == nil {
		for _, t := range e.lib.Tracks {
			if e.lib.Resolve(t.Uuid) == t.Uuid {
				e.entries = append(e.entries, entry{track: t})
			}
		}
		return nil
	}
	for _, ct := range e.lib.CatalogTracks {
		if ct.CatalogUuid != *e.catalog {
			continue
		}
		r, err := readResidual(ct.Ext)
		if err != nil {
			return errors.Wrapf(err, "onelib: catalog track %s", ct.Uuid)
		}
		t, ok := tracks[e.lib.Resolve(ct.TrackUuid)]
		if !ok {
			return errors.Newf("onelib: catalog track %s: no track %s", ct.Uuid, ct.TrackUuid)
		}
		e.entries = append(e.entries, entry{residual: r, track: t})
	}
	return nil
}

func ordered[T any](all []T, uuid func(T) string, first []string, want map[string]bool) []T {
	byUUID := map[string]T{}
	for _, v := range all {
		byUUID[uuid(v)] = v
	}
	var out []T
	seen := map[string]bool{}
	for _, u := range first {
		if v, ok := byUUID[u]; ok && !seen[u] {
			out, seen[u] = append(out, v), true
		}
	}
	for _, v := range all {
		if u := uuid(v); want[u] && !seen[u] {
			out, seen[u] = append(out, v), true
		}
	}
	return out
}

func residualsOf[T any](items []T, ext func(T) *string) ([]Row, error) {
	out := make([]Row, len(items))
	for i, v := range items {
		r, err := readResidual(ext(v))
		if err != nil {
			return nil, err
		}
		out[i] = r
	}
	return out, nil
}

func (e *exporter) entities(ext catalogExt) error {
	exported := map[string]bool{}
	wantAlbums := map[string]bool{}
	for _, en := range e.entries {
		exported[en.track.Uuid] = true
		if en.track.AlbumUuid != nil {
			wantAlbums[*en.track.AlbumUuid] = true
		}
	}
	albums := ordered(e.lib.Albums, func(a cdb.Album) string { return a.Uuid }, ext.Albums, wantAlbums)
	wantArtists := map[string]bool{}
	for _, ta := range e.lib.TrackArtists {
		if exported[ta.TrackUuid] {
			wantArtists[ta.ArtistUuid] = true
		}
	}
	for _, a := range albums {
		if a.ArtistUuid != nil {
			wantArtists[*a.ArtistUuid] = true
		}
	}
	artists := ordered(e.lib.Artists, func(a cdb.Artist) string { return a.Uuid }, ext.Artists, wantArtists)

	residuals, err := residualsOf(artists, func(a cdb.Artist) *string { return a.Ext })
	if err != nil {
		return errors.Wrap(err, "onelib: artists")
	}
	table := e.table("artist")
	table.Rows = nil
	for i, v := range assignIDs(len(artists), pinFrom(residuals, "artist_id")) {
		e.artistID[artists[i].Uuid] = v
		r := Row{"artist_id": v, "name": artists[i].Name, "nameForSearch": nil}
		for c, x := range residuals[i] {
			r[c] = x
		}
		table.Rows = append(table.Rows, r)
	}

	if residuals, err = residualsOf(albums, func(a cdb.Album) *string { return a.Ext }); err != nil {
		return errors.Wrap(err, "onelib: albums")
	}
	table = e.table("album")
	table.Rows = nil
	for i, v := range assignIDs(len(albums), pinFrom(residuals, "album_id")) {
		e.albumIDs[albums[i].Uuid] = v
		var artist any
		if albums[i].ArtistUuid != nil {
			artist = e.artistID[*albums[i].ArtistUuid]
		}
		r := Row{"album_id": v, "artist_id": artist, "image_id": nil, "isComplation": int64(0), "name": albums[i].Name, "nameForSearch": nil}
		for c, x := range residuals[i] {
			r[c] = x
		}
		table.Rows = append(table.Rows, r)
	}
	return nil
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
	e.artist = simple("artist", "name", Row{"nameForSearch": nil})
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
		return Row{"album_id": v, "artist_id": artistID, "image_id": nil, "isComplation": int64(0), "name": name, "nameForSearch": nil}
	})
}

func (e *exporter) albumID(t cdb.Track) any {
	if t.AlbumUuid != nil {
		if v, ok := e.albumIDs[*t.AlbumUuid]; ok {
			return v
		}
	}
	if t.Album == nil {
		return nil
	}
	k := *t.Album + "\x00" + *orEmpty(t.AlbumArtist)
	return e.album.id(&k)
}

func (e *exporter) artistIDs(t cdb.Track) map[string]any {
	linked := map[string]int64{}
	for _, ta := range e.lib.TrackArtists {
		if v, ok := e.artistID[ta.ArtistUuid]; ok && ta.TrackUuid == t.Uuid && ta.Position == 0 {
			linked[ta.Role] = v
		}
	}
	out := map[string]any{}
	for role, name := range map[string]*string{
		cdb.RoleArtist:         t.Artist,
		cdb.RoleComposer:       t.Composer,
		cdb.RoleLyricist:       t.Lyricist,
		cdb.RoleOriginalArtist: t.OriginalArtist,
		cdb.RoleRemixer:        t.Remixer,
	} {
		if v, ok := linked[role]; ok {
			out[role] = v
		} else {
			out[role] = e.artist.id(name)
		}
	}
	return out
}

func (e *exporter) content() map[string][]byte {
	residuals := make([]Row, len(e.entries))
	exported := map[string]bool{}
	for i, en := range e.entries {
		residuals[i] = en.residual
		exported[en.track.Uuid] = true
	}
	ids := assignIDs(len(e.entries), pinFrom(residuals, "content_id"))
	for i, en := range e.entries {
		if _, ok := e.trackIDs[en.track.Uuid]; !ok {
			e.trackIDs[en.track.Uuid] = ids[i]
		}
	}
	selected := map[string]bool{}
	for _, a := range e.lib.Analyses {
		if a.Selected == 1 {
			selected[a.Uuid] = true
		}
	}
	files := map[string][]byte{}
	anlz := map[string]string{}
	artwork := map[string]string{}
	for _, a := range e.lib.Assets {
		if a.TrackUuid == nil {
			if e.catalog == nil && a.Data != nil {
				files[a.Path] = a.Data
			}
			continue
		}
		if !exported[*a.TrackUuid] {
			continue
		}
		if a.Data != nil {
			files[a.Path] = a.Data
		}
		switch {
		case a.Kind == cdb.AssetANLZ && a.AnalysisUuid != nil && selected[*a.AnalysisUuid] && path.Ext(a.Path) == ".DAT":
			anlz[*a.TrackUuid] = devicePath(a.Path)
		case a.Kind == cdb.AssetArtwork && artwork[*a.TrackUuid] == "":
			artwork[*a.TrackUuid] = devicePath(a.Path)
		}
	}
	table := e.table("content")
	for i, en := range e.entries {
		r := e.track(en.track, ids[i])
		if p, ok := anlz[en.track.Uuid]; ok {
			r["analysisDataFilePath"] = p
		}
		if p, ok := artwork[en.track.Uuid]; ok {
			r["image_id"] = e.image.id(&p)
		}
		for c, v := range en.residual {
			r[c] = v
		}
		table.Rows = append(table.Rows, r)
	}
	return files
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
	artists := e.artistIDs(t)
	return Row{
		"album_id":                 e.albumID(t),
		"artist_id_artist":         artists[cdb.RoleArtist],
		"artist_id_composer":       artists[cdb.RoleComposer],
		"artist_id_lyricist":       artists[cdb.RoleLyricist],
		"artist_id_originalArtist": artists[cdb.RoleOriginalArtist],
		"artist_id_remixer":        artists[cdb.RoleRemixer],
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

func (e *exporter) cues() (map[string]int64, error) {
	var cues []cdb.Cue
	for _, c := range e.lib.Cues {
		if _, ok := e.trackIDs[c.TrackUuid]; ok {
			cues = append(cues, c)
		}
	}
	residuals, err := residualsOf(cues, func(c cdb.Cue) *string { return c.Ext })
	if err != nil {
		return nil, errors.Wrap(err, "onelib: cues")
	}
	ids := assignIDs(len(cues), pinFrom(residuals, "cue_id"))
	cueIDs := map[string]int64{}
	table := e.table("cue")
	for i, c := range cues {
		cueIDs[c.Uuid] = ids[i]
		r := Row{
			"beatLoopDenominator": val(c.LoopDenominator),
			"beatLoopNumerator":   val(c.LoopNumerator),
			"colorTableIndex":     val(c.Color),
			"content_id":          e.trackIDs[c.TrackUuid],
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

func sameCatalog(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func (e *exporter) lists(cueIDs map[string]int64) error {
	listIDs := map[string]int64{}
	kinds := map[string]listTable{}
	for _, l := range listTables {
		kinds[l.kind] = l
		var playlists []cdb.Playlist
		for _, p := range e.lib.Playlists {
			if p.Kind == l.kind && sameCatalog(p.CatalogUuid, e.catalog) {
				playlists = append(playlists, p)
			}
		}
		residuals, err := residualsOf(playlists, func(p cdb.Playlist) *string { return p.Ext })
		if err != nil {
			return errors.Wrap(err, "onelib: playlists")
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
	for _, p := range e.lib.Playlists {
		if sameCatalog(p.CatalogUuid, e.catalog) {
			kindOf[p.Uuid] = p.Kind
		}
	}
	for _, item := range e.lib.PlaylistItems {
		l, ok := kinds[kindOf[item.PlaylistUuid]]
		if !ok {
			continue
		}
		var ref int64
		switch {
		case item.TrackUuid != nil && l.itemRef == "content_id":
			ref, ok = e.trackIDs[e.lib.Resolve(*item.TrackUuid)]
		case item.CueUuid != nil && l.itemRef == "cue_id":
			ref, ok = cueIDs[*item.CueUuid]
		default:
			return errors.Newf("onelib: %s item %d: wrong reference for %s", item.PlaylistUuid, item.Position, l.items)
		}
		if !ok {
			continue
		}
		r := Row{l.itemList: listIDs[item.PlaylistUuid], l.itemRef: ref}
		if l.sequenced {
			r["sequenceNo"] = item.Position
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

func (e *exporter) recommended() {
	for _, r := range e.table("recommendedLike").Rows {
		for _, c := range []string{"content_id_1", "content_id_2"} {
			if s := str(r[c]); s != nil {
				if v, ok := e.trackIDs[*s]; ok {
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
