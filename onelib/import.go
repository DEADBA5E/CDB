package onelib

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
)

var roles = map[string]string{
	"artist_id_artist":         cdb.RoleArtist,
	"artist_id_composer":       cdb.RoleComposer,
	"artist_id_lyricist":       cdb.RoleLyricist,
	"artist_id_originalArtist": cdb.RoleOriginalArtist,
	"artist_id_remixer":        cdb.RoleRemixer,
}

func Import(ctx context.Context, db *sql.DB, root string) (cdb.Catalog, error) {
	t, err := ReadFile(ctx, filepath.Join(root, LibraryPath))
	if err != nil {
		return cdb.Catalog{}, err
	}
	lib, err := ToCDB(t, os.DirFS(root))
	if err != nil {
		return cdb.Catalog{}, err
	}
	uri, err := filepath.Abs(root)
	if err != nil {
		return cdb.Catalog{}, errors.Wrap(err, "onelib: import")
	}
	lib.Catalogs[0].Uri = &uri
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return cdb.Catalog{}, errors.Wrap(err, "onelib: import")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return cdb.Catalog{}, errors.Wrap(err, "onelib: import")
	}
	if err := cdb.Save(ctx, tx, lib); err != nil {
		return cdb.Catalog{}, err
	}
	if err := mergeKnownFiles(ctx, tx, lib); err != nil {
		return cdb.Catalog{}, err
	}
	return lib.Catalogs[0], errors.Wrap(tx.Commit(), "onelib: import")
}

func mergeKnownFiles(ctx context.Context, tx *sql.Tx, lib cdb.Library) error {
	all, err := cdb.New(tx).ListCatalogTracks(ctx)
	if err != nil {
		return errors.Wrap(err, "onelib: import")
	}
	catalog := lib.Catalogs[0].Uuid
	known := map[string]string{}
	for _, ct := range all {
		if ct.CatalogUuid != catalog && ct.FileSha256 != nil {
			if _, ok := known[*ct.FileSha256]; !ok {
				known[*ct.FileSha256] = ct.TrackUuid
			}
		}
	}
	merged := map[string]bool{}
	for _, ct := range lib.CatalogTracks {
		if ct.FileSha256 == nil || merged[ct.TrackUuid] {
			continue
		}
		into, ok := known[*ct.FileSha256]
		if !ok || into == ct.TrackUuid {
			continue
		}
		if err := cdb.MergeTx(ctx, tx, ct.TrackUuid, into); err != nil {
			return err
		}
		merged[ct.TrackUuid] = true
	}
	return nil
}

func ToCDB(t Tables, files fs.FS) (cdb.Library, error) {
	lib, err := translate(t, files)
	if err != nil {
		return lib, err
	}
	derived, _, err := FromCDB(lib, lib.Catalogs[0].Uuid)
	if err != nil {
		return lib, err
	}
	return lib, keepResiduals(t, derived, &lib)
}

func keepResiduals(t, derived Tables, lib *cdb.Library) error {
	set := func(ext **string, table string, i int) error {
		var err error
		*ext, err = cdb.ExtSet(*ext, ns, nilRow(residual(rows(t, table)[i], rows(derived, table)[i])))
		return err
	}
	for i := range rows(t, "content") {
		if err := set(&lib.CatalogTracks[i].Ext, "content", i); err != nil {
			return err
		}
	}
	for i := range rows(t, "cue") {
		if err := set(&lib.Cues[i].Ext, "cue", i); err != nil {
			return err
		}
	}
	for i := range rows(t, "artist") {
		if err := set(&lib.Artists[i].Ext, "artist", i); err != nil {
			return err
		}
	}
	for i := range rows(t, "album") {
		if err := set(&lib.Albums[i].Ext, "album", i); err != nil {
			return err
		}
	}
	index := map[string][]int{}
	for i, p := range lib.Playlists {
		index[p.Kind] = append(index[p.Kind], i)
	}
	for _, l := range listTables {
		for i := range rows(t, l.table) {
			if err := set(&lib.Playlists[index[l.kind][i]].Ext, l.table, i); err != nil {
				return err
			}
		}
	}
	return nil
}

func nilRow(r Row) any {
	if r == nil {
		return nil
	}
	return r
}

func rows(t Tables, name string) []Row {
	if tab := t.Tables[name]; tab != nil {
		return tab.Rows
	}
	return nil
}

func readAsset(files fs.FS, p string) []byte {
	if files == nil {
		return nil
	}
	b, err := fs.ReadFile(files, p)
	if err != nil {
		return nil
	}
	return b
}

func fileSHA256(files fs.FS, p string) *string {
	if files == nil {
		return nil
	}
	f, err := files.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil
	}
	sum := hex.EncodeToString(h.Sum(nil))
	return &sum
}

type importer struct {
	albums         map[int64]cdb.Album
	artists        map[int64]cdb.Artist
	catalog        string
	cueByID        map[int64]string
	files          fs.FS
	lib            cdb.Library
	names          map[string]map[int64]*string
	trackByContent map[int64]string
}

func (im *importer) name(table string, v any) *string {
	if num(v) == nil {
		return nil
	}
	return im.names[table][id(v)]
}

func (im *importer) artistName(v any) *string {
	if a, ok := im.artists[id(v)]; ok && num(v) != nil {
		return &a.Name
	}
	return nil
}

func translate(t Tables, files fs.FS) (cdb.Library, error) {
	im := &importer{
		albums:         map[int64]cdb.Album{},
		artists:        map[int64]cdb.Artist{},
		catalog:        cdb.NewID(),
		cueByID:        map[int64]string{},
		files:          files,
		names:          map[string]map[int64]*string{},
		trackByContent: map[int64]string{},
	}
	ext := catalogExt{Schema: t.Schema, Tables: map[string]storedTable{}}
	for name, table := range t.Tables {
		if !handled(name) {
			ext.Tables[name] = toStored(table)
		}
	}
	for table, col := range map[string]string{"color": "name", "genre": "name", "image": "path", "key": "name", "label": "name"} {
		im.names[table] = map[int64]*string{}
		for _, r := range rows(t, table) {
			im.names[table][id(r[table+"_id"])] = str(r[col])
		}
	}
	for _, r := range rows(t, "artist") {
		a := cdb.Artist{Name: *orEmpty(str(r["name"])), Uuid: cdb.NewID()}
		im.artists[id(r["artist_id"])] = a
		im.lib.Artists = append(im.lib.Artists, a)
		ext.Artists = append(ext.Artists, a.Uuid)
	}
	for _, r := range rows(t, "album") {
		a := cdb.Album{Name: *orEmpty(str(r["name"])), Uuid: cdb.NewID()}
		if artist, ok := im.artists[id(r["artist_id"])]; ok && num(r["artist_id"]) != nil {
			a.ArtistUuid = &artist.Uuid
		}
		im.albums[id(r["album_id"])] = a
		im.lib.Albums = append(im.lib.Albums, a)
		ext.Albums = append(ext.Albums, a.Uuid)
	}
	for _, r := range rows(t, "content") {
		im.content(r)
	}
	if err := im.cues(t); err != nil {
		return im.lib, err
	}
	for _, l := range listTables {
		if err := im.lists(t, l); err != nil {
			return im.lib, err
		}
	}
	if like := t.Tables["recommendedLike"]; like != nil {
		s := toStored(like)
		for _, r := range s.Rows {
			for i, c := range s.Columns {
				if uuid, ok := im.trackByContent[id(r[i])]; ok && (c == "content_id_1" || c == "content_id_2") {
					r[i] = uuid
				}
			}
		}
		ext.Tables["recommendedLike"] = s
	}
	catalog := cdb.Catalog{Kind: cdb.CatalogOneLibrary, Uuid: im.catalog}
	for _, r := range rows(t, "property") {
		catalog.Name = str(r["deviceName"])
	}
	var err error
	if catalog.Ext, err = cdb.ExtSet(nil, ns, ext); err != nil {
		return im.lib, err
	}
	im.lib.Catalogs = []cdb.Catalog{catalog}
	return im.lib, nil
}

func (im *importer) content(r Row) {
	trackUUID := cdb.NewID()
	im.trackByContent[id(r["content_id"])] = trackUUID
	t := im.track(r, trackUUID)
	im.lib.Tracks = append(im.lib.Tracks, t)
	for col, role := range roles {
		if a, ok := im.artists[id(r[col])]; ok && num(r[col]) != nil {
			im.lib.TrackArtists = append(im.lib.TrackArtists, cdb.TrackArtist{ArtistUuid: a.Uuid, Role: role, TrackUuid: trackUUID})
		}
	}
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, cdb.CatalogTrack{
		CatalogUuid: im.catalog,
		FileSha256:  fileSHA256Of(im.files, t.FilePath),
		FileSize:    t.FileSize,
		Path:        t.FilePath,
		SourceID:    itoa(id(r["content_id"])),
		TrackUuid:   trackUUID,
		Uuid:        cdb.NewID(),
	})
	im.analysis(r, trackUUID)
	if img := im.name("image", r["image_id"]); img != nil {
		im.artwork(*img, trackUUID)
	}
}

func fileSHA256Of(files fs.FS, p *string) *string {
	if p == nil {
		return nil
	}
	return fileSHA256(files, *p)
}

func (im *importer) track(r Row, uuid string) cdb.Track {
	var filePath, album, albumArtist, albumUUID *string
	if p := str(r["path"]); p != nil {
		lp := libraryPath(*p)
		filePath = &lp
	}
	if a, ok := im.albums[id(r["album_id"])]; ok && num(r["album_id"]) != nil {
		album, albumUUID = &a.Name, &a.Uuid
		for _, artist := range im.artists {
			if a.ArtistUuid != nil && artist.Uuid == *a.ArtistUuid {
				albumArtist = &artist.Name
			}
		}
	}
	return cdb.Track{
		AddedAt:        date(r["dateAdded"]),
		Album:          album,
		AlbumArtist:    albumArtist,
		AlbumUuid:      albumUUID,
		Artist:         im.artistName(r["artist_id_artist"]),
		Bitrate:        num(r["bitrate"]),
		Color:          im.name("color", r["color_id"]),
		Comment:        str(r["djComment"]),
		Composer:       im.artistName(r["artist_id_composer"]),
		CreatedAt:      date(r["dateCreated"]),
		DiscNumber:     num(r["discNo"]),
		Duration:       num(r["length"]),
		FilePath:       filePath,
		FileSize:       num(r["fileSize"]),
		Genre:          im.name("genre", r["genre_id"]),
		Isrc:           str(r["isrc"]),
		Key:            camelot(im.name("key", r["key_id"])),
		Label:          im.name("label", r["label_id"]),
		Lyricist:       im.artistName(r["artist_id_lyricist"]),
		MixName:        str(r["subtitle"]),
		OriginalArtist: im.artistName(r["artist_id_originalArtist"]),
		PlayCount:      num(r["djPlayCount"]),
		Rating:         num(r["rating"]),
		ReleaseDate:    str(r["releaseDate"]),
		Remixer:        im.artistName(r["artist_id_remixer"]),
		SampleDepth:    num(r["bitDepth"]),
		SampleRate:     num(r["samplingRate"]),
		Tempo:          num(r["bpmx100"]),
		Title:          str(r["title"]),
		TrackNumber:    num(r["trackNo"]),
		Uuid:           uuid,
		Year:           num(r["releaseYear"]),
	}
}

func (im *importer) analysis(r Row, trackUUID string) {
	p := str(r["analysisDataFilePath"])
	if p == nil || *p == "" {
		return
	}
	a := cdb.Analysis{
		Engine:    Engine,
		Key:       camelot(im.name("key", r["key_id"])),
		Selected:  1,
		Tempo:     num(r["bpmx100"]),
		TrackUuid: trackUUID,
		Uuid:      cdb.NewID(),
	}
	base := strings.TrimSuffix(libraryPath(*p), path.Ext(*p))
	for _, ext := range anlzExts {
		data := readAsset(im.files, base+ext)
		if data == nil {
			continue
		}
		asset := cdb.NewAsset(&trackUUID, cdb.AssetANLZ, base+ext, data)
		asset.AnalysisUuid = &a.Uuid
		im.lib.Assets = append(im.lib.Assets, asset)
	}
	im.lib.Analyses = append(im.lib.Analyses, a)
}

func (im *importer) artwork(img, trackUUID string) {
	p := libraryPath(img)
	for _, a := range []struct {
		kind string
		path string
	}{{kind: cdb.AssetArtwork, path: p}, {kind: cdb.AssetThumbnail, path: thumbnailPath(p)}} {
		data := readAsset(im.files, a.path)
		if data == nil {
			continue
		}
		asset := cdb.NewAsset(&trackUUID, a.kind, a.path, data)
		asset.Mime = mime(a.path)
		im.lib.Assets = append(im.lib.Assets, asset)
	}
}

func (im *importer) cues(t Tables) error {
	for _, r := range rows(t, "cue") {
		trackUUID, ok := im.trackByContent[id(r["content_id"])]
		if !ok {
			return errors.Newf("onelib: cue %d: no content %d", id(r["cue_id"]), id(r["content_id"]))
		}
		c := cdb.Cue{
			ActiveLoop:      num(r["isActiveLoop"]),
			Color:           num(r["colorTableIndex"]),
			Comment:         str(r["cueComment"]),
			EndUs:           num(r["outUsec"]),
			Kind:            cdbCueKind(r["kind"]),
			LoopDenominator: num(r["beatLoopDenominator"]),
			LoopNumerator:   num(r["beatLoopNumerator"]),
			StartUs:         num(r["inUsec"]),
			TrackUuid:       trackUUID,
			Uuid:            cdb.NewID(),
		}
		im.cueByID[id(r["cue_id"])] = c.Uuid
		im.lib.Cues = append(im.lib.Cues, c)
	}
	return nil
}

func (im *importer) lists(t Tables, l listTable) error {
	uuidByID := map[int64]string{}
	for _, r := range rows(t, l.table) {
		uuidByID[id(r[l.id])] = cdb.NewID()
	}
	for _, r := range rows(t, l.table) {
		var folder int64
		if id(r["attribute"]) == 1 {
			folder = 1
		}
		p := cdb.Playlist{CatalogUuid: &im.catalog, Folder: folder, Kind: l.kind, Name: str(r["name"]), Position: id(r["sequenceNo"]), Uuid: uuidByID[id(r[l.id])]}
		if parent := id(r[l.parent]); parent != 0 {
			uuid, ok := uuidByID[parent]
			if !ok {
				return errors.Newf("onelib: %s %d: no parent %d", l.table, id(r[l.id]), parent)
			}
			p.ParentUuid = &uuid
		}
		im.lib.Playlists = append(im.lib.Playlists, p)
	}
	next := map[string]int64{}
	for _, r := range rows(t, l.items) {
		list, ok := uuidByID[id(r[l.itemList])]
		if !ok {
			return errors.Newf("onelib: %s: no %s %d", l.items, l.table, id(r[l.itemList]))
		}
		item := cdb.PlaylistItem{PlaylistUuid: list, Position: next[list]}
		next[list]++
		if l.sequenced {
			item.Position = id(r["sequenceNo"])
		}
		refs := im.trackByContent
		if l.itemRef == "cue_id" {
			refs = im.cueByID
		}
		ref, ok := refs[id(r[l.itemRef])]
		if !ok {
			return errors.Newf("onelib: %s: no %s %d", l.items, l.itemRef, id(r[l.itemRef]))
		}
		if l.itemRef == "cue_id" {
			item.CueUuid = &ref
		} else {
			item.TrackUuid = &ref
		}
		im.lib.PlaylistItems = append(im.lib.PlaylistItems, item)
	}
	return nil
}

func orEmpty(s *string) *string {
	if s == nil {
		e := ""
		return &e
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

func cdbCueKind(v any) string {
	if k, ok := cdb.CueKindFromRekordbox(id(v)); ok {
		return k
	}
	return cdb.CueMemory
}
