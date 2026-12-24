package folder

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
	"github.com/tommyo123/mtag"
)

const (
	CatalogKind = "folder"
	Provider    = "file"
)

var (
	ErrImported = errors.New("folder: already imported")
	audioExts   = []string{".aif", ".aiff", ".flac", ".m4a", ".mp3", ".wav"}
)

func Import(ctx context.Context, db *sql.DB, root string) (cdb.Catalog, error) {
	abs, err := Root(root)
	if err != nil {
		return cdb.Catalog{}, err
	}
	uri := fileURI(abs)
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM catalogs WHERE source_uri=?", uri).Scan(&n); err != nil {
		return cdb.Catalog{}, errors.Wrap(err, "folder")
	}
	if n > 0 {
		return cdb.Catalog{}, errors.Wrapf(ErrImported, "%s", abs)
	}
	lib, err := Read(ctx, abs)
	if err != nil {
		return cdb.Catalog{}, err
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return cdb.Catalog{}, err
	}
	return lib.Catalogs[0], nil
}

func Root(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", errors.Wrap(err, "folder")
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", errors.Wrap(err, "folder")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", errors.Wrap(err, "folder")
	}
	if !st.IsDir() {
		return "", errors.Newf("folder: %s is not a directory", dir)
	}
	return abs, nil
}

type importer struct {
	albums        map[string]string
	artists       map[string]string
	catalog       cdb.Catalog
	catalogTracks map[string]string
	lib           cdb.Library
	root          string
	tracks        map[string]string
}

func Read(ctx context.Context, root string) (cdb.Library, error) {
	abs, err := Root(root)
	if err != nil {
		return cdb.Library{}, err
	}
	now := cdb.Now()
	im := &importer{
		albums:        map[string]string{},
		artists:       map[string]string{},
		catalog:       cdb.Catalog{CreatedAt: &now, Kind: CatalogKind, Name: new(filepath.Base(abs)), SourceUri: new(fileURI(abs)), UpdatedAt: &now, Uuid: cdb.NewUUID()},
		catalogTracks: map[string]string{},
		root:          abs,
		tracks:        map[string]string{},
	}
	im.lib.Catalogs = []cdb.Catalog{im.catalog}
	var audio, playlists []string
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") && p != abs {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch ext := strings.ToLower(filepath.Ext(p)); {
		case slices.Contains(audioExts, ext):
			audio = append(audio, p)
		case ext == ".m3u", ext == ".m3u8":
			playlists = append(playlists, p)
		}
		return nil
	})
	if err != nil {
		return cdb.Library{}, errors.Wrap(err, "folder")
	}
	for _, p := range audio {
		if err := ctx.Err(); err != nil {
			return cdb.Library{}, err
		}
		if err := im.track(p); err != nil {
			return cdb.Library{}, errors.Wrapf(err, "folder: %s", p)
		}
	}
	for i, p := range playlists {
		if err := im.playlist(p, int64(i+1)); err != nil {
			return cdb.Library{}, errors.Wrapf(err, "folder: %s", p)
		}
	}
	return im.lib, nil
}

func (im *importer) track(file string) error {
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	f, err := mtag.Open(file, mtag.WithReadOnly(), mtag.WithSkipAttachments())
	if err != nil {
		return err
	}
	defer f.Close()
	rel, err := filepath.Rel(im.root, file)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	source := custom(f, "url", "\xa9url")
	artist := text(strings.Join(values(f, f.Artist(), "artist"), ", "))
	albumArtist := text(strings.Join(values(f, f.AlbumArtist(), "albumartist"), ", "))
	title := text(f.Title())
	if title == nil {
		title = new(strings.TrimSuffix(path.Base(rel), path.Ext(rel)))
	}
	ct := cdb.CatalogTrack{
		AddedAt:     new(cdb.NewTime(st.ModTime())),
		Album:       text(f.Album()),
		AlbumArtist: albumArtist,
		Artist:      artist,
		Bpm100:      tempo(custom(f, "bpm", "tbpm", "tmpo")),
		CatalogUuid: im.catalog.Uuid,
		Comment:     text(f.Comment()),
		Composer:    text(f.Composer()),
		DiscNumber:  positive(f.Disc()),
		FileName:    new(path.Base(rel)),
		FilePath:    &rel,
		FileSize:    new(st.Size()),
		FileUri:     new(fileURI(file)),
		Genre:       text(f.Genre()),
		Isrc:        text(custom(f, "isrc", "tsrc")),
		Key:         key(custom(f, "initialkey", "tkey")),
		ObservedAt:  im.catalog.CreatedAt,
		Provider:    Provider,
		RecordLabel: text(f.Publisher()),
		ReleasedAt:  day(custom(f, "date", "tdrc", "\xa9day")),
		Title:       title,
		TrackNumber: positive(f.Track()),
		Uuid:        cdb.NewUUID(),
		Year:        positive(f.Year()),
	}
	// ! mtag reports a core sample rate but no duration for streams it can't fully parse, such as HE-AAC.
	if a := f.AudioProperties(); a.Duration > 0 {
		ct.Bitrate = positive(a.Bitrate / 1000)
		ct.Duration = positive(int(a.Duration.Round(time.Second) / time.Second))
		ct.SampleDepth = positive(a.BitDepth)
		ct.SampleRate = positive(a.SampleRate)
	}
	if source != "" {
		ids, err := json.Marshal(map[string]string{"url": source})
		if err != nil {
			return err
		}
		ct.ExternalIds = new(string(ids))
	}
	same := source + "\x00" + strings.ToLower(orEmpty(ct.Isrc)+"\x00"+orEmpty(ct.Artist)+"\x00"+*title)
	uuid, ok := im.tracks[same]
	if !ok || source == "" {
		uuid = im.canonical(ct)
		im.tracks[same] = uuid
		im.artwork(uuid, f.Images())
	}
	ct.TrackUuid = uuid
	im.catalogTracks[file] = ct.Uuid
	im.lib.CatalogTracks = append(im.lib.CatalogTracks, ct)
	return nil
}

func (im *importer) canonical(ct cdb.CatalogTrack) string {
	t := cdb.Track{
		AddedAt:      ct.AddedAt,
		AlbumUuid:    im.album(ct.Album, ct.AlbumArtist, path.Dir(*ct.FilePath)),
		ArtistUuid:   im.artist(ct.Artist),
		Bitrate:      ct.Bitrate,
		Bpm100:       ct.Bpm100,
		Comment:      ct.Comment,
		ComposerUuid: im.artist(ct.Composer),
		DiscNumber:   ct.DiscNumber,
		Duration:     ct.Duration,
		FileName:     ct.FileName,
		FilePath:     ct.FilePath,
		FileSize:     ct.FileSize,
		Genre:        ct.Genre,
		Isrc:         ct.Isrc,
		Key:          ct.Key,
		RecordLabel:  ct.RecordLabel,
		ReleasedAt:   ct.ReleasedAt,
		SampleDepth:  ct.SampleDepth,
		SampleRate:   ct.SampleRate,
		Title:        ct.Title,
		TrackNumber:  ct.TrackNumber,
		Uuid:         cdb.NewUUID(),
		Year:         ct.Year,
	}
	im.lib.Tracks = append(im.lib.Tracks, t)
	return t.Uuid
}

func (im *importer) artist(name *string) *string {
	if name == nil {
		return nil
	}
	uuid, ok := im.artists[*name]
	if !ok {
		uuid = cdb.NewUUID()
		im.artists[*name] = uuid
		im.lib.Artists = append(im.lib.Artists, cdb.Artist{Name: name, Uuid: uuid})
	}
	return &uuid
}

func (im *importer) album(name, artist *string, dir string) *string {
	if name == nil {
		return nil
	}
	artistUUID := im.artist(artist)
	k := dir + "\x00" + *name
	if artistUUID != nil {
		k = *artistUUID + "\x00" + *name
	}
	uuid, ok := im.albums[k]
	if !ok {
		uuid = cdb.NewUUID()
		im.albums[k] = uuid
		im.lib.Albums = append(im.lib.Albums, cdb.Album{ArtistUuid: artistUUID, Name: name, Uuid: uuid})
	}
	return &uuid
}

func (im *importer) artwork(track string, pictures []mtag.Picture) {
	if len(pictures) == 0 {
		return
	}
	p := pictures[max(slices.IndexFunc(pictures, func(p mtag.Picture) bool { return p.Type == mtag.PictureCoverFront }), 0)]
	if len(p.Data) == 0 {
		return
	}
	sum := sha256.Sum256(p.Data)
	im.lib.ArtworkFiles = append(im.lib.ArtworkFiles, cdb.ArtworkFile{
		Data: p.Data, Kind: new("artwork"), Mime: text(p.MIME), Provider: new(Provider), Sha256: new(hex.EncodeToString(sum[:])), TrackUuid: track,
	})
}

func (im *importer) playlist(file string, position int64) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if dir := filepath.Base(filepath.Dir(file)); name == "_"+dir {
		name = dir
	}
	p := cdb.CatalogPlaylist{CatalogUuid: im.catalog.Uuid, Kind: "playlist", Name: name, Position: position, Uuid: cdb.NewUUID()}
	im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, p)
	lines := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	var n int64
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry := filepath.FromSlash(line)
		if !filepath.IsAbs(entry) {
			entry = filepath.Join(filepath.Dir(file), entry)
		}
		uuid, err := im.entry(filepath.Clean(entry))
		if err != nil {
			return errors.Wrapf(err, "entry %q", line)
		}
		n++
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, cdb.CatalogPlaylistTrack{CatalogTrackUuid: uuid, CatalogUuid: im.catalog.Uuid, PlaylistUuid: p.Uuid, Position: n})
	}
	return lines.Err()
}

// ! A playlist can spell a name in another case or Unicode normalization than the file system lists it.
func (im *importer) entry(file string) (string, error) {
	if uuid, ok := im.catalogTracks[file]; ok {
		return uuid, nil
	}
	want, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	for name, uuid := range im.catalogTracks {
		if st, err := os.Stat(name); err == nil && os.SameFile(want, st) {
			return uuid, nil
		}
	}
	return "", errors.New("not an imported audio file")
}

func values(f *mtag.File, first, name string) []string {
	if vs := f.CustomValues(name); len(vs) > 1 {
		return vs
	}
	return []string{first}
}

func custom(f *mtag.File, names ...string) string {
	for _, t := range f.Tags() {
		for _, k := range t.Keys() {
			short := k[strings.LastIndex(k, ":")+1:]
			for _, name := range names {
				if strings.EqualFold(short, name) {
					if v := strings.TrimSpace(t.Get(k)); v != "" {
						return v
					}
				}
			}
		}
	}
	for _, name := range names {
		if v := strings.TrimSpace(f.CustomValue(name)); v != "" {
			return v
		}
	}
	return ""
}

func tempo(s string) *int64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || v > 655.35 {
		return nil
	}
	return new(int64(v*100 + 0.5))
}

func key(s string) *string {
	k, ok := cdb.KeyFromName(s)
	if !ok {
		return nil
	}
	return &k
}

func day(s string) *cdb.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil
	}
	return new(cdb.NewTime(t))
}

func positive(n int) *int64 {
	if n <= 0 {
		return nil
	}
	return new(int64(n))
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
