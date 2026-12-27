package itunes

import (
	"cmp"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	"golang.org/x/text/unicode/norm"
)

const (
	CatalogKind = "itunes"
	Provider    = "itunes"
)

const (
	SkipAudiobook  = "audiobook"
	SkipITunesU    = "itunes_u"
	SkipNoLocation = "no_location"
	SkipNotAudio   = "not_audio"
	SkipPodcast    = "podcast"
	SkipRemote     = "remote"
	SkipVideo      = "video"
	SkipVoiceMemo  = "voice_memo"
)

const (
	audiobooksKind = 5
	voiceMemosKind = 17
)

var (
	audioExts     = []string{".aac", ".aif", ".aifc", ".aiff", ".alac", ".caf", ".flac", ".m4a", ".m4p", ".mp2", ".mp3", ".ogg", ".wav"}
	audiobookExts = []string{".aa", ".aax", ".m4b"}
	builtInFlags  = []string{"Audiobooks", "Books", "Movies", "Music", "Party Shuffle", "Podcasts", "Purchased Music", "TV Shows", "iTunesU"}
	videoExts     = []string{".m4v", ".mov", ".mp4"}
)

type Library struct {
	ApplicationVersion string
	// ! Coerced counts the values Read couldn't parse and left out, and the characters it replaced.
	Coerced      int
	Date         time.Time
	MusicFolder  string
	Path         string
	PersistentID string
	Playlists    []Playlist
	Tracks       []Track
	folders      map[string]bool
}

type Track struct {
	Album       string
	AlbumArtist string
	Artist      string
	// ! Audiobook is set for tracks iTunes flags as audiobooks or lists in its Audiobooks playlist.
	Audiobook      bool
	BPM            int64
	BitRate        int64
	Comments       string
	Composer       string
	DateAdded      time.Time
	Disabled       bool
	DiscNumber     int64
	Genre          string
	HasVideo       bool
	ID             int64
	ITunesU        bool
	Kind           string
	Location       string
	Movie          bool
	MusicVideo     bool
	Name           string
	PersistentID   string
	PlayCount      int64
	Podcast        bool
	Rating         int64
	RatingComputed bool
	ReleaseDate    time.Time
	SampleRate     int64
	Size           int64
	TVShow         bool
	TotalTime      int64
	TrackNumber    int64
	TrackType      string
	// ! VoiceMemo is set for tracks iTunes lists in its Voice Memos playlist or tags with the Voice Memo genre.
	VoiceMemo bool
	Year      int64
}

type Playlist struct {
	BuiltIn            bool
	DistinguishedKind  int64
	Folder             bool
	ID                 int64
	Items              []int64
	Name               string
	ParentPersistentID string
	PersistentID       string
	Smart              bool
}

func ReadFile(ctx context.Context, file string) (Library, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return Library{}, errors.Wrap(err, "itunes")
	}
	f, err := os.Open(abs)
	if err != nil {
		return Library{}, errors.Wrap(err, "itunes")
	}
	defer f.Close()
	l, err := Read(ctx, f)
	l.Path = abs
	return l, err
}

func Read(ctx context.Context, r io.Reader) (Library, error) {
	v, coerced, err := decodePlist(ctx, r)
	if err != nil {
		return Library{}, err
	}
	root, ok := v.(dict)
	if !ok {
		return Library{}, errors.New("itunes: library is not a dictionary")
	}
	tracks, ok := root["Tracks"].(dict)
	if !ok {
		return Library{}, errors.New("itunes: not an iTunes library: it has no Tracks dictionary")
	}
	l := Library{
		ApplicationVersion: root.str("Application Version"),
		Coerced:            coerced,
		Date:               root.date("Date"),
		MusicFolder:        root.str("Music Folder"),
		PersistentID:       root.str("Library Persistent ID"),
	}
	for _, v := range tracks {
		if d, ok := v.(dict); ok {
			l.Tracks = append(l.Tracks, track(d))
		}
	}
	slices.SortFunc(l.Tracks, func(a, b Track) int { return cmp.Compare(a.ID, b.ID) })
	for _, v := range root.array("Playlists") {
		if d, ok := v.(dict); ok {
			l.Playlists = append(l.Playlists, playlist(d))
		}
	}
	audiobooks, voiceMemos := map[int64]bool{}, map[int64]bool{}
	for _, p := range l.Playlists {
		for _, id := range p.Items {
			switch p.DistinguishedKind {
			case audiobooksKind:
				audiobooks[id] = true
			case voiceMemosKind:
				voiceMemos[id] = true
			}
		}
	}
	l.folders = map[string]bool{}
	libraryFolder := l.Root()
	for i, t := range l.Tracks {
		l.Tracks[i].Audiobook = t.Audiobook || audiobooks[t.ID]
		l.Tracks[i].VoiceMemo = voiceMemos[t.ID] || strings.EqualFold(t.Genre, "Voice Memo")
		if rel, ok := below(libraryFolder, t.cleanPath()); ok && strings.Contains(rel, "/") {
			l.folders[nameKey(rel[:strings.Index(rel, "/")])] = true
		}
	}
	return l, nil
}

func track(d dict) Track {
	return Track{
		Album:          d.str("Album"),
		AlbumArtist:    d.str("Album Artist"),
		Artist:         d.str("Artist"),
		Audiobook:      d.bool("Audiobook"),
		BPM:            d.int("BPM"),
		BitRate:        d.int("Bit Rate"),
		Comments:       d.str("Comments"),
		Composer:       d.str("Composer"),
		DateAdded:      d.date("Date Added"),
		Disabled:       d.bool("Disabled"),
		DiscNumber:     d.int("Disc Number"),
		Genre:          d.str("Genre"),
		HasVideo:       d.bool("Has Video"),
		ID:             d.int("Track ID"),
		ITunesU:        d.bool("iTunesU"),
		Kind:           d.str("Kind"),
		Location:       d.str("Location"),
		Movie:          d.bool("Movie"),
		MusicVideo:     d.bool("Music Video"),
		Name:           d.str("Name"),
		PersistentID:   d.str("Persistent ID"),
		PlayCount:      d.int("Play Count"),
		Podcast:        d.bool("Podcast"),
		Rating:         d.int("Rating"),
		RatingComputed: d.bool("Rating Computed"),
		ReleaseDate:    d.date("Release Date"),
		SampleRate:     d.int("Sample Rate"),
		Size:           d.int("Size"),
		TVShow:         d.bool("TV Show"),
		TotalTime:      d.int("Total Time"),
		TrackNumber:    d.int("Track Number"),
		TrackType:      d.str("Track Type"),
		Year:           d.int("Year"),
	}
}

func playlist(d dict) Playlist {
	p := Playlist{
		BuiltIn:            d.bool("Master") || d.int("Distinguished Kind") != 0 || d["Visible"] == false,
		DistinguishedKind:  d.int("Distinguished Kind"),
		Folder:             d.bool("Folder"),
		ID:                 d.int("Playlist ID"),
		Name:               d.str("Name"),
		ParentPersistentID: d.str("Parent Persistent ID"),
		PersistentID:       d.str("Playlist Persistent ID"),
		Smart:              d["Smart Info"] != nil || d["Smart Criteria"] != nil,
	}
	for _, flag := range builtInFlags {
		p.BuiltIn = p.BuiltIn || d.bool(flag)
	}
	for _, v := range d.array("Playlist Items") {
		if item, ok := v.(dict); ok && item.int("Track ID") != 0 {
			p.Items = append(p.Items, item.int("Track ID"))
		}
	}
	return p
}

// ! Skipped is what an import leaves out: tracks keyed by SkipReason, and smart playlists.
type Skipped struct {
	SmartPlaylists []Playlist
	Tracks         map[string][]Track
}

func (l Library) Skipped() Skipped {
	s := Skipped{Tracks: map[string][]Track{}}
	for _, t := range l.Tracks {
		if reason := t.SkipReason(); reason != "" {
			s.Tracks[reason] = append(s.Tracks[reason], t)
		}
	}
	for _, p := range l.Playlists {
		if !p.BuiltIn && p.smartList() {
			s.SmartPlaylists = append(s.SmartPlaylists, p)
		}
	}
	return s
}

// ! A smart playlist is a rule CDB can't store, so it is left out rather than frozen as a list. iTunes marks
// ! folders smart as well, and those stay.
func (p Playlist) smartList() bool { return p.Smart && !p.Folder }

func (t Track) FilePath() string {
	return locationPath(t.Location)
}

func (t Track) cleanPath() string {
	return clean(t.FilePath())
}

// ! Root is the library folder: the parent of its Music Folder, such as iTunes Media. It is empty
// ! when that would be a filesystem or volume root, which holds more than one library.
func (l Library) Root() string {
	music := l.musicFolder()
	if music == "" {
		return ""
	}
	root := path.Dir(music)
	if strings.HasPrefix(music, "//") && !strings.HasPrefix(root, "//") {
		root = "/" + root
	}
	if volumeRoot(root) {
		return ""
	}
	return root
}

func (l Library) musicFolder() string {
	return clean(locationPath(l.MusicFolder))
}

func volumeRoot(p string) bool {
	if unc, ok := strings.CutPrefix(p, "//"); ok {
		return strings.Count(unc, "/") < 2
	}
	return p == "/" || p == "." || strings.EqualFold(p, "/Volumes") || strings.EqualFold(path.Dir(p), "/Volumes") || strings.HasSuffix(p, ":") && !strings.Contains(p, "/")
}

// ! RelPath is the track's path below the library folder, matched case-insensitively as macOS
// ! volumes are. A track recorded on another machine or volume is matched by the library folder's
// ! name followed by one of the library's own top-level folders, such as iTunes Media, when that
// ! pair appears exactly once in its path. RelPath is empty for a track stored elsewhere.
func (l Library) RelPath(t Track) string {
	root, p := l.Root(), t.cleanPath()
	if root == "" || p == "" {
		return ""
	}
	if rel, ok := below(root, p); ok {
		return rel
	}
	segments := strings.Split(p, "/")
	match := -1
	for i := 0; i+2 < len(segments); i++ {
		if sameName(segments[i], path.Base(root)) && l.topFolder(segments[i+1]) {
			if match >= 0 {
				return ""
			}
			match = i
		}
	}
	if match < 0 {
		return ""
	}
	if rel := strings.Join(segments[match+1:], "/"); fs.ValidPath(rel) {
		return rel
	}
	return ""
}

func (l Library) topFolder(name string) bool {
	return sameName(name, path.Base(l.musicFolder())) || l.folders[nameKey(name)]
}

// ! below matches names after normalizing them to NFC and folding case, and returns the rest of p
// ! as written, so it still names the file on filesystems that don't normalize.
func below(root, p string) (string, bool) {
	if root == "" || p == "" {
		return "", false
	}
	rs, ps := strings.Split(strings.TrimSuffix(root, "/"), "/"), strings.Split(p, "/")
	if len(ps) <= len(rs) {
		return "", false
	}
	for i, r := range rs {
		if !sameName(r, ps[i]) {
			return "", false
		}
	}
	rel := strings.Join(ps[len(rs):], "/")
	return rel, fs.ValidPath(rel)
}

func sameName(a, b string) bool {
	return a == b || strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

func nameKey(name string) string {
	return strings.ToLower(norm.NFC.String(name))
}

func clean(p string) string {
	if p == "" {
		return ""
	}
	c := path.Clean(p)
	if strings.HasPrefix(p, "//") {
		return "/" + c
	}
	return c
}

func locationPath(loc string) string {
	if len(loc) < len("file://") || !strings.EqualFold(loc[:len("file://")], "file://") {
		return ""
	}
	host, p, ok := strings.Cut(loc[len("file://"):], "/")
	if !ok {
		return ""
	}
	p = strings.ToValidUTF8(unescape("/"+p), "\uFFFD")
	switch {
	case host != "" && !strings.EqualFold(host, "localhost"):
		return "//" + host + p
	case len(p) > 2 && p[2] == ':':
		return p[1:]
	}
	return p
}

func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if c, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(c))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ! SkipReason says why ToCDB leaves the track out, or is empty for a local audio file it imports.
// ! An English Kind that names audio, such as MPEG-4 audio file, outranks the file extension.
func (t Track) SkipReason() string {
	ext := strings.ToLower(path.Ext(t.FilePath()))
	audioKind := strings.Contains(strings.ToLower(t.Kind), "audio")
	switch {
	case t.TrackType != "File":
		return SkipRemote
	case t.Location == "":
		return SkipNoLocation
	case t.FilePath() == "":
		return SkipRemote
	case t.Podcast:
		return SkipPodcast
	case t.ITunesU:
		return SkipITunesU
	case t.VoiceMemo:
		return SkipVoiceMemo
	case t.Audiobook || slices.Contains(audiobookExts, ext):
		return SkipAudiobook
	case t.HasVideo || t.Movie || t.MusicVideo || t.TVShow:
		return SkipVideo
	case audioKind:
		return ""
	case slices.Contains(videoExts, ext):
		return SkipVideo
	case !slices.Contains(audioExts, ext):
		return SkipNotAudio
	}
	return ""
}
