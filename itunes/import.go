package itunes

import (
	"context"
	"encoding/json"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/convert"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

// ! Source is an iTunes or Music.app library, from its XML export.
type Source struct{ File string }

func (s Source) Read(ctx context.Context) (cdb.Library, importer.Report, error) {
	l, err := ReadFile(ctx, s.File)
	if err != nil {
		return cdb.Library{}, importer.Report{}, err
	}
	lib, err := ToCDB(l)
	return lib, l.report(), err
}

type builder struct {
	catalog       cdb.Catalog
	catalogTracks map[int64]string
	entities      *convert.Entities
	lib           cdb.Library
	observed      *cdb.Time
}

func ToCDB(l Library) (cdb.Library, error) {
	im := &builder{catalog: convert.NewCatalog(CatalogKind, catalogName(l.Path)), catalogTracks: map[int64]string{}, observed: convert.Timestamp(l.Date)}
	im.entities = convert.NewEntities(&im.lib)
	if l.Path != "" {
		im.catalog.SourceUri = new(convert.FileURI(l.Path, l.PersistentID))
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

// ! bestRating is five stars.
const bestRating = 100

func catalogName(file string) string {
	if file == "" {
		return "iTunes Library"
	}
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (im *builder) track(t Track, rel string) error {
	filePath := t.FilePath()
	ids, err := json.Marshal(map[string]any{"persistent_id": t.PersistentID, "track_id": t.ID})
	if err != nil {
		return errors.Wrap(err, "itunes: external ids")
	}
	ct := cdb.CatalogTrack{
		AddedAt:     convert.Timestamp(t.DateAdded),
		Album:       convert.Text(t.Album),
		AlbumArtist: convert.Text(t.AlbumArtist),
		Artist:      convert.Text(t.Artist),
		Bitrate:     convert.Positive(t.BitRate),
		Bpm100:      convert.Positive(t.BPM * 100),
		CatalogUuid: im.catalog.Uuid,
		Comment:     convert.Text(t.Comments),
		Composer:    convert.Text(t.Composer),
		DiscCount:   convert.Positive(t.DiscCount),
		DiscNumber:  convert.Positive(t.DiscNumber),
		Duration:    convert.Positive((t.TotalTime + 500) / 1000),
		ExternalIds: new(string(ids)),
		FileName:    new(path.Base(filePath)),
		FilePath:    &filePath,
		FileSize:    convert.Positive(t.Size),
		FileUri:     &t.Location,
		Genre:       convert.Text(t.Genre),
		ObservedAt:  im.observed,
		PlayCount:   convert.Positive(t.PlayCount),
		Provider:    Provider,
		ReleasedAt:  convert.Day(t.ReleaseDate),
		SampleRate:  convert.Positive(t.SampleRate),
		Title:       convert.Text(t.Name),
		TrackCount:  convert.Positive(t.TrackCount),
		TrackNumber: convert.Positive(t.TrackNumber),
		Uuid:        cdb.NewUUID(),
		Year:        convert.Positive(t.Year),
	}
	if !t.RatingComputed {
		ct.Rating = convert.Rating(t.Rating, bestRating)
	}
	track := cdb.Track{
		AddedAt:      ct.AddedAt,
		AlbumUuid:    im.entities.Album(ct.Album, ct.AlbumArtist, path.Dir(filePath)),
		ArtistUuid:   im.entities.Artist(ct.Artist),
		Bitrate:      ct.Bitrate,
		Bpm100:       ct.Bpm100,
		Comment:      ct.Comment,
		ComposerUuid: im.entities.Artist(ct.Composer),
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

func (im *builder) playlists(lists []Playlist) {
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
	var nodes []cdb.CatalogPlaylist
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
	im.lib.CatalogPlaylists = convert.Tree(nodes)
	convert.Number(im.lib.CatalogPlaylists)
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
