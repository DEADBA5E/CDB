package folder

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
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

	"github.com/DEADBA5E/CDB/internal/artwork"
)

const (
	CatalogKind = "folder"
	Provider    = "file"
)

var audioExts = []string{".aif", ".aiff", ".flac", ".m4a", ".mp3", ".wav"}

func resolve(file string) (string, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return "", errors.Wrap(err, "folder")
	}
	abs, err = filepath.EvalSymlinks(abs)
	return abs, errors.Wrap(err, "folder")
}

func Root(dir string) (string, error) {
	abs, err := resolve(dir)
	if err != nil {
		return "", err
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

func IsAudio(file string) bool {
	return slices.Contains(audioExts, strings.ToLower(filepath.Ext(file)))
}

type importer struct {
	added        map[string]bool
	albums       map[string]string
	art          map[string]*cdb.ArtworkFile
	artists      map[string]string
	catalog      cdb.Catalog
	changes      Changes
	covers       map[string]*cdb.ArtworkFile
	images       map[string]*cdb.ArtworkFile
	infos        map[string]fs.FileInfo
	known        known
	lib          cdb.Library
	playlistRows []cdb.CatalogPlaylist
	present      map[string]string
	refills      map[string]func([]string) []string
	relocated    map[string]bool
	root         string
	tracks       map[string]string
	unreadable   []string
}

func newImporter(root string, c cdb.Catalog) *importer {
	return &importer{
		added: map[string]bool{}, albums: map[string]string{}, art: map[string]*cdb.ArtworkFile{}, artists: map[string]string{}, catalog: c, covers: map[string]*cdb.ArtworkFile{}, images: map[string]*cdb.ArtworkFile{}, known: newKnown(), present: map[string]string{}, refills: map[string]func([]string) []string{}, relocated: map[string]bool{}, root: root, tracks: map[string]string{},
	}
}

func newCatalog(kind, file string) cdb.Catalog {
	now := cdb.Now()
	return cdb.Catalog{CreatedAt: &now, Kind: kind, Name: new(filepath.Base(file)), SourceUri: new(fileURI(file)), UpdatedAt: &now, Uuid: cdb.NewUUID()}
}

func Read(ctx context.Context, root string) (cdb.Library, error) {
	abs, err := Root(root)
	if err != nil {
		return cdb.Library{}, err
	}
	im := newImporter(abs, newCatalog(CatalogKind, abs))
	im.lib.Catalogs = []cdb.Catalog{im.catalog}
	audio, playlists, err := im.walk(ctx)
	if err != nil {
		return cdb.Library{}, err
	}
	if err := im.scan(ctx, audio, playlists); err != nil {
		return cdb.Library{}, err
	}
	if len(im.changes.Skipped) > 0 {
		return cdb.Library{}, im.changes.Skipped[0]
	}
	return im.lib, nil
}

func (im *importer) walk(ctx context.Context) (audio, playlists []string, err error) {
	err = filepath.WalkDir(im.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil && p != im.root {
			im.skip(p, err)
			rel, relErr := im.rel(p)
			im.unreadable = append(im.unreadable, rel)
			return relErr
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") && p != im.root {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch ext := strings.ToLower(filepath.Ext(p)); {
		case IsAudio(p):
			audio = append(audio, p)
		case ext == ".m3u", ext == ".m3u8":
			playlists = append(playlists, p)
		}
		return nil
	})
	return audio, playlists, errors.Wrap(err, "folder")
}

func (im *importer) read(file string) (cdb.CatalogTrack, []mtag.Picture, error) {
	st, err := os.Stat(file)
	if err != nil {
		return cdb.CatalogTrack{}, nil, err
	}
	f, err := mtag.Open(file, mtag.WithReadOnly(), mtag.WithSkipAttachments())
	if err != nil {
		return cdb.CatalogTrack{}, nil, err
	}
	defer f.Close()
	rel, err := im.rel(file)
	if err != nil {
		return cdb.CatalogTrack{}, nil, err
	}
	print, err := fingerprint(file)
	if err != nil {
		return cdb.CatalogTrack{}, nil, err
	}
	source := custom(f, "url", "\xa9url")
	artist := text(strings.Join(values(f, f.Artist(), "artist"), ", "))
	albumArtist := text(strings.Join(values(f, f.AlbumArtist(), "albumartist"), ", "))
	title := text(f.Title())
	if title == nil {
		title = new(strings.TrimSuffix(path.Base(rel), path.Ext(rel)))
	}
	ct := cdb.CatalogTrack{
		AddedAt:          new(cdb.NewTime(st.ModTime())),
		Album:            text(f.Album()),
		AlbumArtist:      albumArtist,
		Artist:           artist,
		AudioFingerprint: print,
		Bpm100:           tempo(custom(f, "bpm", "tbpm", "tmpo")),
		CatalogUuid:      im.catalog.Uuid,
		Comment:          text(f.Comment()),
		Composer:         text(f.Composer()),
		DiscCount:        positive(f.DiscTotal()),
		DiscNumber:       positive(f.Disc()),
		FileName:         new(path.Base(rel)),
		FilePath:         &rel,
		FileSize:         new(st.Size()),
		FileUri:          new(fileURI(file)),
		Genre:            text(f.Genre()),
		Isrc:             text(custom(f, "isrc", "tsrc")),
		Key:              key(custom(f, "initialkey", "tkey")),
		ObservedAt:       im.catalog.UpdatedAt,
		Provider:         Provider,
		RecordLabel:      text(f.Publisher()),
		ReleasedAt:       day(custom(f, "date", "tdrc", "\xa9day")),
		Title:            title,
		TrackCount:       positive(f.TrackTotal()),
		TrackNumber:      positive(f.Track()),
		Uuid:             cdb.NewUUID(),
		Year:             positive(f.Year()),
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
			return cdb.CatalogTrack{}, nil, err
		}
		ct.ExternalIds = new(string(ids))
	}
	return ct, f.Images(), nil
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
		DiscCount:    ct.DiscCount,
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
		TrackCount:   ct.TrackCount,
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

func (im *importer) cover(pictures []mtag.Picture) *cdb.ArtworkFile {
	if len(pictures) == 0 {
		return nil
	}
	p := pictures[max(slices.IndexFunc(pictures, func(p mtag.Picture) bool { return p.Type == mtag.PictureCoverFront }), 0)]
	if len(p.Data) == 0 {
		return nil
	}
	id := digest(p.Data)
	art, ok := im.images[id]
	if !ok {
		data, mime := slices.Clone(p.Data), text(p.MIME)
		if small, err := artwork.Fit(data, artwork.Medium); err == nil {
			data, mime = small, new(artwork.MIME)
		}
		art = &cdb.ArtworkFile{Data: data, Kind: new("artwork"), Mime: mime, Provider: new(Provider), Sha256: new(digest(data))}
		im.images[id] = art
	}
	return new(*art)
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ! fingerprint is the MD5 of the decoded audio that a FLAC file keeps in its header, so it stays the same
// ! when only the file's tags or cover change. Other files have none.
func fingerprint(file string) (*string, error) {
	const infoAt, sumAt = 4, 26
	if !strings.EqualFold(filepath.Ext(file), ".flac") {
		return nil, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, sumAt+md5.Size)
	if _, err := io.ReadFull(f, b); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	sum := b[sumAt:]
	if string(b[:infoAt]) != "fLaC" || b[infoAt]&0x7f != 0 || bytes.Equal(sum, make([]byte, md5.Size)) {
		return nil, nil
	}
	return new("flac-md5:" + hex.EncodeToString(sum)), nil
}

func (im *importer) rel(file string) (string, error) {
	rel, err := filepath.Rel(im.root, file)
	return filepath.ToSlash(rel), err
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
	if err != nil || !(v > 0 && v <= 655.35) {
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

// ! URIPath is the file path of a file: URI as catalogs record it.
func URIPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", errors.Wrap(err, "folder")
	}
	return uriPath(u), nil
}

func uriPath(u *url.URL) string {
	p := filepath.FromSlash(u.Path)
	if rest := strings.TrimPrefix(p, string(filepath.Separator)); filepath.VolumeName(rest) != "" {
		return rest
	}
	return p
}
