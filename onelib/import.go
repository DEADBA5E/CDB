package onelib

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
)

func Import(ctx context.Context, db *sql.DB, root string) (cdb.Library, error) {
	t, err := ReadFile(ctx, filepath.Join(root, LibraryPath))
	if err != nil {
		return cdb.Library{}, err
	}
	lib, err := ToCDB(t, os.DirFS(root))
	if err != nil {
		return lib, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return lib, errors.Wrap(err, "onelib: import")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return lib, errors.Wrap(err, "onelib: import")
	}
	if err := cdb.Save(ctx, tx, lib); err != nil {
		return lib, err
	}
	return lib, errors.Wrap(tx.Commit(), "onelib: import")
}

func ToCDB(t Tables, files fs.FS) (cdb.Library, error) {
	lib, err := translate(t, files)
	if err != nil {
		return lib, err
	}
	derived, _, err := FromCDB(lib)
	if err != nil {
		return lib, err
	}
	if err := keepResiduals(t, derived, &lib); err != nil {
		return lib, err
	}
	return lib, nil
}

func keepResiduals(t, derived Tables, lib *cdb.Library) error {
	var err error
	for i, row := range rows(t, "content") {
		if lib.Tracks[i].Ext, err = cdb.ExtSet(lib.Tracks[i].Ext, ns, nilRow(residual(row, rows(derived, "content")[i]))); err != nil {
			return err
		}
	}
	cues := rows(derived, "cue")
	for i, row := range rows(t, "cue") {
		if lib.Cues[i].Ext, err = cdb.ExtSet(lib.Cues[i].Ext, ns, nilRow(residual(row, cues[i]))); err != nil {
			return err
		}
	}
	index := map[string][]int{}
	for i, p := range lib.Playlists {
		index[p.Kind] = append(index[p.Kind], i)
	}
	for _, l := range listTables {
		got := rows(derived, l.table)
		for i, row := range rows(t, l.table) {
			p := &lib.Playlists[index[l.kind][i]]
			if p.Ext, err = cdb.ExtSet(p.Ext, ns, nilRow(residual(row, got[i]))); err != nil {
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

type names struct {
	album map[int64][2]*string
	byID  map[string]map[int64]*string
}

func readNames(t Tables) names {
	n := names{album: map[int64][2]*string{}, byID: map[string]map[int64]*string{}}
	for table, col := range map[string]string{"artist": "name", "color": "name", "genre": "name", "image": "path", "key": "name", "label": "name"} {
		n.byID[table] = map[int64]*string{}
		for _, r := range rows(t, table) {
			n.byID[table][id(r[table+"_id"])] = str(r[col])
		}
	}
	for _, r := range rows(t, "album") {
		n.album[id(r["album_id"])] = [2]*string{str(r["name"]), n.name("artist", r["artist_id"])}
	}
	return n
}

func (n names) name(table string, v any) *string {
	if num(v) == nil {
		return nil
	}
	return n.byID[table][id(v)]
}

func translate(t Tables, files fs.FS) (cdb.Library, error) {
	var lib cdb.Library
	schema, err := json.Marshal(t.Schema)
	if err != nil {
		return lib, errors.Wrap(err, "onelib: schema")
	}
	lib.Meta = append(lib.Meta, cdb.Meta{Key: metaSchema, Value: string(schema)})
	n := readNames(t)
	trackByContent := map[int64]string{}
	used := map[string]bool{}
	for _, r := range rows(t, "content") {
		uuid := cdb.ID(ns, "content", *orEmpty(str(r["path"])))
		if used[uuid] || str(r["path"]) == nil || *str(r["path"]) == "" {
			uuid = cdb.ID(ns, "content", "id", itoa(id(r["content_id"])))
		}
		used[uuid] = true
		trackByContent[id(r["content_id"])] = uuid
		lib.Tracks = append(lib.Tracks, track(r, n, uuid))
		lib.Analyses, lib.Assets = analysis(r, n, uuid, files, lib.Analyses, lib.Assets)
		if img := n.name("image", r["image_id"]); img != nil {
			lib.Assets = artwork(*img, uuid, files, lib.Assets)
		}
	}
	cueByID := map[int64]string{}
	for _, r := range rows(t, "cue") {
		trackUUID, ok := trackByContent[id(r["content_id"])]
		if !ok {
			return lib, errors.Newf("onelib: cue %d: no content %d", id(r["cue_id"]), id(r["content_id"]))
		}
		c := cdb.Cue{
			ActiveLoop:      num(r["isActiveLoop"]),
			Color:           num(r["colorTableIndex"]),
			Comment:         str(r["cueComment"]),
			EndUs:           num(r["outUsec"]),
			Kind:            id(r["kind"]),
			LoopDenominator: num(r["beatLoopDenominator"]),
			LoopNumerator:   num(r["beatLoopNumerator"]),
			StartUs:         num(r["inUsec"]),
			TrackUuid:       trackUUID,
			Uuid:            cdb.ID(ns, "cue", itoa(id(r["cue_id"]))),
		}
		cueByID[id(r["cue_id"])] = c.Uuid
		lib.Cues = append(lib.Cues, c)
	}
	for _, l := range listTables {
		if lib, err = lists(t, l, lib, trackByContent, cueByID); err != nil {
			return lib, err
		}
	}
	for name, table := range t.Tables {
		if handled(name) {
			continue
		}
		b, err := json.Marshal(toStored(table))
		if err != nil {
			return lib, errors.Wrapf(err, "onelib: %s", name)
		}
		lib.Meta = append(lib.Meta, cdb.Meta{Key: metaPrefix + name, Value: string(b)})
	}
	if like := t.Tables["recommendedLike"]; like != nil {
		s := toStored(like)
		for _, r := range s.Rows {
			for i, c := range s.Columns {
				if c == "content_id_1" || c == "content_id_2" {
					if uuid, ok := trackByContent[id(r[i])]; ok {
						r[i] = uuid
					}
				}
			}
		}
		b, err := json.Marshal(s)
		if err != nil {
			return lib, errors.Wrap(err, "onelib: recommendedLike")
		}
		lib.Meta = append(lib.Meta, cdb.Meta{Key: metaPrefix + "recommendedLike", Value: string(b)})
	}
	return lib, nil
}

func orEmpty(s *string) *string {
	if s == nil {
		e := ""
		return &e
	}
	return s
}

func track(r Row, n names, uuid string) cdb.Track {
	album := n.album[id(r["album_id"])]
	var filePath *string
	if p := str(r["path"]); p != nil {
		lp := libraryPath(*p)
		filePath = &lp
	}
	return cdb.Track{
		AddedAt:        date(r["dateAdded"]),
		Album:          album[0],
		AlbumArtist:    album[1],
		Artist:         n.name("artist", r["artist_id_artist"]),
		Bitrate:        num(r["bitrate"]),
		Color:          n.name("color", r["color_id"]),
		Comment:        str(r["djComment"]),
		Composer:       n.name("artist", r["artist_id_composer"]),
		CreatedAt:      date(r["dateCreated"]),
		DiscNumber:     num(r["discNo"]),
		Duration:       num(r["length"]),
		FilePath:       filePath,
		FileSize:       num(r["fileSize"]),
		Genre:          n.name("genre", r["genre_id"]),
		Isrc:           str(r["isrc"]),
		Key:            n.name("key", r["key_id"]),
		Label:          n.name("label", r["label_id"]),
		Lyricist:       n.name("artist", r["artist_id_lyricist"]),
		MixName:        str(r["subtitle"]),
		OriginalArtist: n.name("artist", r["artist_id_originalArtist"]),
		PlayCount:      num(r["djPlayCount"]),
		Rating:         num(r["rating"]),
		ReleaseDate:    str(r["releaseDate"]),
		Remixer:        n.name("artist", r["artist_id_remixer"]),
		SampleDepth:    num(r["bitDepth"]),
		SampleRate:     num(r["samplingRate"]),
		Tempo:          num(r["bpmx100"]),
		Title:          str(r["title"]),
		TrackNumber:    num(r["trackNo"]),
		Uuid:           uuid,
		Year:           num(r["releaseYear"]),
	}
}

func analysis(r Row, n names, trackUUID string, files fs.FS, analyses []cdb.Analysis, assets []cdb.Asset) ([]cdb.Analysis, []cdb.Asset) {
	p := str(r["analysisDataFilePath"])
	if p == nil || *p == "" {
		return analyses, assets
	}
	a := cdb.Analysis{
		Engine:    Engine,
		Key:       n.name("key", r["key_id"]),
		Selected:  1,
		Tempo:     num(r["bpmx100"]),
		TrackUuid: trackUUID,
		Uuid:      cdb.ID(trackUUID, "analysis", Engine),
	}
	base := strings.TrimSuffix(libraryPath(*p), path.Ext(*p))
	for _, ext := range anlzExts {
		ap := base + ext
		data := readAsset(files, ap)
		if data == nil {
			continue
		}
		asset := cdb.NewAsset(&trackUUID, cdb.AssetANLZ, ap, data)
		asset.AnalysisUuid = &a.Uuid
		assets = append(assets, asset)
	}
	return append(analyses, a), assets
}

func artwork(img, trackUUID string, files fs.FS, assets []cdb.Asset) []cdb.Asset {
	p := libraryPath(img)
	for _, a := range []struct {
		kind string
		path string
	}{{kind: cdb.AssetArtwork, path: p}, {kind: cdb.AssetThumbnail, path: thumbnailPath(p)}} {
		data := readAsset(files, a.path)
		if data == nil {
			continue
		}
		asset := cdb.NewAsset(&trackUUID, a.kind, a.path, data)
		asset.Mime = mime(a.path)
		assets = append(assets, asset)
	}
	return assets
}

func lists(t Tables, l listTable, lib cdb.Library, trackByContent, cueByID map[int64]string) (cdb.Library, error) {
	uuidByID := map[int64]string{}
	for _, r := range rows(t, l.table) {
		uuidByID[id(r[l.id])] = cdb.ID(ns, l.kind, itoa(id(r[l.id])))
	}
	for _, r := range rows(t, l.table) {
		var folder int64
		if id(r["attribute"]) == 1 {
			folder = 1
		}
		p := cdb.Playlist{Folder: folder, Kind: l.kind, Name: str(r["name"]), Position: id(r["sequenceNo"]), Uuid: uuidByID[id(r[l.id])]}
		if parent := id(r[l.parent]); parent != 0 {
			uuid, ok := uuidByID[parent]
			if !ok {
				return lib, errors.Newf("onelib: %s %d: no parent %d", l.table, id(r[l.id]), parent)
			}
			p.ParentUuid = &uuid
		}
		lib.Playlists = append(lib.Playlists, p)
	}
	next := map[string]int64{}
	for _, r := range rows(t, l.items) {
		list, ok := uuidByID[id(r[l.itemList])]
		if !ok {
			return lib, errors.Newf("onelib: %s: no %s %d", l.items, l.table, id(r[l.itemList]))
		}
		item := cdb.PlaylistItem{PlaylistUuid: list, Position: next[list]}
		next[list]++
		if l.sequenced {
			item.Position = id(r["sequenceNo"])
		}
		refs := trackByContent
		if l.itemRef == "cue_id" {
			refs = cueByID
		}
		ref, ok := refs[id(r[l.itemRef])]
		if !ok {
			return lib, errors.Newf("onelib: %s: no %s %d", l.items, l.itemRef, id(r[l.itemRef]))
		}
		if l.itemRef == "cue_id" {
			item.CueUuid = &ref
		} else {
			item.TrackUuid = &ref
		}
		lib.PlaylistItems = append(lib.PlaylistItems, item)
	}
	return lib, nil
}
