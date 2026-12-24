package folder

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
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
	albums     map[string]string
	art        map[string]*cdb.ArtworkFile
	artists    map[string]string
	catalog    cdb.Catalog
	changes    Changes
	covers     map[string]*cdb.ArtworkFile
	images     map[string][]byte
	infos      map[string]fs.FileInfo
	known      known
	lib        cdb.Library
	present    map[string]string
	replaced   []string
	root       string
	tracks     map[string]string
	unlisted   []string
	unreadable []string
}

func newImporter(root string, c cdb.Catalog) *importer {
	return &importer{
		albums: map[string]string{}, art: map[string]*cdb.ArtworkFile{}, artists: map[string]string{}, catalog: c, covers: map[string]*cdb.ArtworkFile{}, images: map[string][]byte{}, known: newKnown(), present: map[string]string{}, root: root, tracks: map[string]string{},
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
		ObservedAt:  im.catalog.UpdatedAt,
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

func (im *importer) cover(pictures []mtag.Picture) *cdb.ArtworkFile {
	if len(pictures) == 0 {
		return nil
	}
	p := pictures[max(slices.IndexFunc(pictures, func(p mtag.Picture) bool { return p.Type == mtag.PictureCoverFront }), 0)]
	if len(p.Data) == 0 {
		return nil
	}
	sum := sha256.Sum256(p.Data)
	id := hex.EncodeToString(sum[:])
	if _, ok := im.images[id]; !ok {
		im.images[id] = slices.Clone(p.Data)
	}
	return &cdb.ArtworkFile{Data: im.images[id], Kind: new("artwork"), Mime: text(p.MIME), Provider: new(Provider), Sha256: &id}
}

// ! An entry that doesn't resolve is empty, and names has its file name.
type list struct {
	edited  bool
	entries []string
	name    string
	names   []string
	uuid    string
}

// ! A playlist is recognized by its path, or by its entries after it moved, which gives it the
// ! new path's UUID. One whose file is gone stays.
func (im *importer) playlists(files []string) {
	var fresh []list
	for _, file := range files {
		l, err := im.list(file)
		if err != nil {
			im.skip(file, err)
			continue
		}
		fresh = append(fresh, l)
	}
	for _, match := range []func(list) (cdb.CatalogPlaylist, bool){im.known.playlistAtPath, im.known.samePlaylist, im.renamedPlaylist, im.known.namedPlaylist} {
		fresh = slices.DeleteFunc(fresh, func(l list) bool {
			p, ok := match(l)
			if !ok {
				return false
			}
			old := im.known.entries[p.Uuid]
			entries := im.restore(l, old)
			if p.Uuid != l.uuid {
				im.replaced = append(im.replaced, p.Uuid)
				p.Name, p.Uuid = l.name, l.uuid
				im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, p)
				im.fill(p.Uuid, entries)
			} else if !slices.Equal(entries, old) {
				im.unlisted = append(im.unlisted, p.Uuid)
				im.fill(p.Uuid, entries)
			}
			return true
		})
	}
	for _, l := range fresh {
		im.known.lastPosition++
		p := cdb.CatalogPlaylist{CatalogUuid: im.catalog.Uuid, Kind: "playlist", Name: l.name, Position: im.known.lastPosition, Uuid: l.uuid}
		im.lib.CatalogPlaylists = append(im.lib.CatalogPlaylists, p)
		im.fill(p.Uuid, im.restore(l, nil))
	}
}

// ! A line stops resolving when its file moves and the playlist isn't rewritten. Until someone edits the
// ! playlist it keeps such entries where they were; after that, a line stands for the old entry with its name.
func (im *importer) restore(l list, old []string) []string {
	if !l.edited && slices.Contains(l.entries, "") {
		if len(l.entries) != len(old) {
			return merged(l.resolved(), old)
		}
		out := slices.Clone(l.entries)
		for i, e := range out {
			if e == "" {
				out[i] = old[i]
			}
		}
		return out
	}
	return im.named(l, old)
}

func (im *importer) named(l list, old []string) []string {
	out, left := slices.Clone(l.entries), slices.Clone(old)
	for _, e := range l.resolved() {
		if at := slices.Index(left, e); at >= 0 {
			left = slices.Delete(left, at, at+1)
		}
	}
	for i, e := range out {
		if e != "" {
			continue
		}
		if at := slices.IndexFunc(left, func(o string) bool { return stem(l.names[i]) == stem(im.known.fileNames[o]) }); at >= 0 {
			out[i] = left[at]
			left = slices.Delete(left, at, at+1)
		}
	}
	return list{entries: out}.resolved()
}

func (l list) resolved() []string {
	return slices.DeleteFunc(slices.Clone(l.entries), func(e string) bool { return e == "" })
}

func merged(entries, old []string) []string {
	var at int
	for _, o := range old {
		if i := slices.Index(entries[at:], o); i >= 0 {
			at += i + 1
			continue
		}
		entries = slices.Insert(entries, at, o)
		at++
	}
	return entries
}

// ! The hash of a path takes the place of a UUIDv7's random bits, after the catalog's timestamp.
func playlistUUID(catalog, rel string) string {
	const timestamp = len("00000000-0000")
	sum := sha256.Sum256([]byte(catalog + "/" + rel))
	h := hex.EncodeToString(sum[:])
	return catalog[:timestamp] + "-7" + h[:3] + "-8" + h[3:6] + "-" + h[6:18]
}

// ! A file's name without its extension and leading track number.
func stem(name string) string {
	name = strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
	if s := strings.TrimLeft(name, "0123456789.-_ "); s != "" {
		return s
	}
	return name
}

func (im *importer) fill(playlist string, entries []string) {
	im.changes.Playlists++
	for i, uuid := range entries {
		im.lib.CatalogPlaylistTracks = append(im.lib.CatalogPlaylistTracks, cdb.CatalogPlaylistTrack{CatalogTrackUuid: uuid, CatalogUuid: im.catalog.Uuid, PlaylistUuid: playlist, Position: int64(i + 1)})
	}
}

func (im *importer) list(file string) (list, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return list{}, err
	}
	st, err := os.Stat(file)
	if err != nil {
		return list{}, err
	}
	rel, err := im.rel(file)
	if err != nil {
		return list{}, err
	}
	l := list{edited: im.known.synced == nil || st.ModTime().After(im.known.synced.Time), name: strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), uuid: playlistUUID(im.catalog.Uuid, rel)}
	if dir := filepath.Base(filepath.Dir(file)); l.name == "_"+dir {
		l.name = dir
	}
	lines := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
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
			im.skip(file, errors.Wrapf(err, "entry %q", line))
			l.entries, l.names = append(l.entries, ""), append(l.names, filepath.Base(entry))
			continue
		}
		l.entries, l.names = append(l.entries, uuid), append(l.names, "")
	}
	return l, lines.Err()
}

// ! A playlist can spell a name in another case or Unicode normalization than the file system lists it.
func (im *importer) entry(file string) (string, error) {
	if uuid, ok := im.present[file]; ok {
		return uuid, nil
	}
	want, err := os.Stat(file)
	if err != nil {
		if rel, relErr := im.rel(file); relErr == nil {
			if i, ok := im.known.paths[rel]; ok {
				return im.known.rows[i].Uuid, nil
			}
		}
		return "", err
	}
	if real, err := filepath.EvalSymlinks(file); err == nil && im.present[real] != "" {
		return im.present[real], nil
	}
	if im.infos == nil {
		im.infos = map[string]fs.FileInfo{}
		for name, uuid := range im.present {
			if st, err := os.Stat(name); err == nil {
				im.infos[uuid] = st
			}
		}
	}
	for uuid, st := range im.infos {
		if os.SameFile(want, st) {
			return uuid, nil
		}
	}
	return "", errors.New("not an imported audio file")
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

func uriPath(u *url.URL) string {
	p := filepath.FromSlash(u.Path)
	if rest := strings.TrimPrefix(p, string(filepath.Separator)); filepath.VolumeName(rest) != "" {
		return rest
	}
	return p
}
