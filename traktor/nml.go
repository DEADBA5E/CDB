package traktor

import (
	"context"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	CatalogKind = "traktor"
	Provider    = "traktor"
)

const (
	CueTypeCue int64 = iota
	CueTypeFadeIn
	CueTypeFadeOut
	CueTypeLoad
	CueTypeGrid
	CueTypeLoop
)

const (
	NodeFolder    = "folder"
	NodePlaylist  = "playlist"
	NodeSmartlist = "smartlist"
)

// ! builtInLists are the playlists Traktor makes for itself at the top of the tree.
var builtInLists = []string{"_LOOPS", "_RECORDINGS"}

type Collection struct {
	Entries  []Entry
	Modified time.Time
	Path     string
	// ! Playlists are the nodes under Traktor's $ROOT folder, without its built-in playlists.
	Playlists []Node
	Version   string
}

type Entry struct {
	Album      string
	Artist     string
	BPM        float64
	Bitrate    int64
	Comment    string
	Cues       []Cue
	Genre      string
	ImportDate time.Time
	// ! Key is the key as Traktor shows it, in the notation it was set to, such as 1m in Open Key.
	Key         string
	Label       string
	LastPlayed  time.Time
	Location    Location
	MusicalKey  *int64
	PlayCount   int64
	Playtime    float64
	Ranking     int64
	ReleaseDate time.Time
	Remixer     string
	Title       string
	TrackNumber int64
}

// ! A Cue's Start and Len are in milliseconds. HotCue is the slot from 0, or -1 when it has none.
type Cue struct {
	HotCue int64
	Len    float64
	Name   string
	Start  float64
	Type   int64
}

// ! A Location is where the file was on the machine that wrote the collection: Dir is a path from the
// ! volume's root with each folder followed by "/:", such as "/:Users/:dj/:".
type Location struct {
	Dir    string
	File   string
	Volume string
}

type Node struct {
	Children []Node
	// ! Keys are the Location keys of a playlist's entries, in order.
	Keys []string
	Kind string
	Name string
}

type xmlNML struct {
	Entries []xmlEntry `xml:"COLLECTION>ENTRY"`
	Root    *xmlNode   `xml:"PLAYLISTS>NODE"`
	Version string     `xml:"VERSION,attr"`
}

type xmlEntry struct {
	Album struct {
		Title string `xml:"TITLE,attr"`
		Track string `xml:"TRACK,attr"`
	} `xml:"ALBUM"`
	Artist string `xml:"ARTIST,attr"`
	Cues   []struct {
		HotCue string `xml:"HOTCUE,attr"`
		Len    string `xml:"LEN,attr"`
		Name   string `xml:"NAME,attr"`
		Start  string `xml:"START,attr"`
		Type   string `xml:"TYPE,attr"`
	} `xml:"CUE_V2"`
	Info struct {
		Bitrate    string `xml:"BITRATE,attr"`
		Comment    string `xml:"COMMENT,attr"`
		Genre      string `xml:"GENRE,attr"`
		ImportDate string `xml:"IMPORT_DATE,attr"`
		Key        string `xml:"KEY,attr"`
		Label      string `xml:"LABEL,attr"`
		LastPlayed string `xml:"LAST_PLAYED,attr"`
		PlayCount  string `xml:"PLAYCOUNT,attr"`
		Playtime   string `xml:"PLAYTIME,attr"`
		PlaytimeF  string `xml:"PLAYTIME_FLOAT,attr"`
		Ranking    string `xml:"RANKING,attr"`
		Release    string `xml:"RELEASE_DATE,attr"`
		Remixer    string `xml:"REMIXER,attr"`
	} `xml:"INFO"`
	Key *struct {
		Value string `xml:"VALUE,attr"`
	} `xml:"MUSICAL_KEY"`
	Location Location `xml:"LOCATION"`
	Tempo    struct {
		BPM string `xml:"BPM,attr"`
	} `xml:"TEMPO"`
	Title string `xml:"TITLE,attr"`
}

type xmlNode struct {
	Name     string `xml:"NAME,attr"`
	Playlist struct {
		Entries []struct {
			Key struct {
				Key string `xml:"KEY,attr"`
			} `xml:"PRIMARYKEY"`
		} `xml:"ENTRY"`
	} `xml:"PLAYLIST"`
	Subnodes []xmlNode `xml:"SUBNODES>NODE"`
	Type     string    `xml:"TYPE,attr"`
}

func (l *Location) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for _, a := range start.Attr {
		switch a.Name.Local {
		case "DIR":
			l.Dir = a.Value
		case "FILE":
			l.File = a.Value
		case "VOLUME":
			l.Volume = a.Value
		}
	}
	return d.Skip()
}

func ReadFile(ctx context.Context, file string) (Collection, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return Collection{}, errors.Wrap(err, "traktor")
	}
	f, err := os.Open(abs)
	if err != nil {
		return Collection{}, errors.Wrap(err, "traktor")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Collection{}, errors.Wrap(err, "traktor")
	}
	c, err := Read(ctx, f)
	c.Modified, c.Path = st.ModTime(), abs
	return c, err
}

func Read(ctx context.Context, r io.Reader) (Collection, error) {
	var doc xmlNML
	d := xml.NewDecoder(r)
	start, err := root(d)
	if err != nil {
		return Collection{}, err
	}
	if err := d.DecodeElement(&doc, &start); err != nil {
		return Collection{}, errors.Wrap(err, "traktor")
	}
	if err := ctx.Err(); err != nil {
		return Collection{}, err
	}
	c := Collection{Version: doc.Version}
	for _, e := range doc.Entries {
		c.Entries = append(c.Entries, entry(e))
	}
	if doc.Root != nil {
		for _, n := range doc.Root.Subnodes {
			if !isBuiltIn(n) {
				c.Playlists = append(c.Playlists, node(n))
			}
		}
	}
	return c, nil
}

func root(d *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.StartElement{}, errors.Wrap(err, "traktor: not a Traktor collection")
		}
		if start, ok := tok.(xml.StartElement); ok {
			if start.Name.Local != "NML" {
				return start, errors.Newf("traktor: not a Traktor collection: it starts with %s, not NML", start.Name.Local)
			}
			return start, nil
		}
	}
}

func isBuiltIn(n xmlNode) bool {
	for _, name := range builtInLists {
		if n.Type == "PLAYLIST" && n.Name == name {
			return true
		}
	}
	return false
}

func entry(e xmlEntry) Entry {
	out := Entry{
		Album:       e.Album.Title,
		Artist:      e.Artist,
		BPM:         float(e.Tempo.BPM),
		Bitrate:     integer(e.Info.Bitrate),
		Comment:     e.Info.Comment,
		Genre:       e.Info.Genre,
		ImportDate:  date(e.Info.ImportDate),
		Key:         e.Info.Key,
		Label:       e.Info.Label,
		LastPlayed:  date(e.Info.LastPlayed),
		Location:    e.Location,
		PlayCount:   integer(e.Info.PlayCount),
		Playtime:    float(e.Info.PlaytimeF),
		Ranking:     integer(e.Info.Ranking),
		ReleaseDate: date(e.Info.Release),
		Remixer:     e.Info.Remixer,
		Title:       e.Title,
		TrackNumber: integer(e.Album.Track),
	}
	if out.Playtime == 0 {
		out.Playtime = float(e.Info.Playtime)
	}
	if e.Key != nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(e.Key.Value), 10, 64); err == nil {
			out.MusicalKey = &v
		}
	}
	for _, c := range e.Cues {
		hot := int64(-1)
		if v, err := strconv.ParseInt(strings.TrimSpace(c.HotCue), 10, 64); err == nil {
			hot = v
		}
		out.Cues = append(out.Cues, Cue{HotCue: hot, Len: float(c.Len), Name: c.Name, Start: float(c.Start), Type: integer(c.Type)})
	}
	return out
}

func node(n xmlNode) Node {
	out := Node{Kind: NodePlaylist, Name: n.Name}
	switch n.Type {
	case "FOLDER":
		out.Kind = NodeFolder
		for _, s := range n.Subnodes {
			out.Children = append(out.Children, node(s))
		}
	case "SMARTLIST":
		out.Kind = NodeSmartlist
	default:
		for _, e := range n.Playlist.Entries {
			out.Keys = append(out.Keys, e.Key.Key)
		}
	}
	return out
}

func float(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}

func integer(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return int64(float(s))
	}
	return n
}

// ! date reads Traktor's dates, such as 2016/8/9.
func date(s string) time.Time {
	t, err := time.Parse("2006/1/2", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

// ! Key is how Traktor's playlists refer to the entry: the volume, directory and file joined.
func (l Location) Key() string {
	return l.Volume + l.Dir + l.File
}

// ! Path is the file's path from its volume's root, such as /Users/dj/a.mp3. A "/" inside a name is
// ! the ":" of the name on disk, as macOS shows it.
func (l Location) Path() string {
	if l.File == "" {
		return ""
	}
	var segments []string
	for _, s := range strings.Split(l.Dir, "/:") {
		if s != "" {
			segments = append(segments, strings.ReplaceAll(s, "/", ":"))
		}
	}
	return "/" + strings.Join(append(segments, strings.ReplaceAll(l.File, "/", ":")), "/")
}
