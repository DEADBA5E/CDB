// ! Package convert has the rules that every import follows to turn another library's values into CDB's.
package convert

import (
	"cmp"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// ! bestRating is five stars.
const bestRating = 5 * cdb.RatingPerStar

func NewCatalog(kind, name string) cdb.Catalog {
	now := cdb.Now()
	return cdb.Catalog{CreatedAt: &now, Kind: kind, Name: Text(name), UpdatedAt: &now, Uuid: cdb.NewUUID()}
}

// ! Entities makes the artists and albums of a library, one for each name.
type Entities struct {
	albums  map[string]string
	artists map[string]string
	lib     *cdb.Library
}

func NewEntities(lib *cdb.Library) *Entities {
	return &Entities{albums: map[string]string{}, artists: map[string]string{}, lib: lib}
}

// ! Artist is the same for names that differ only in case or Unicode normal form.
func (e *Entities) Artist(name *string) *string {
	if name == nil {
		return nil
	}
	k := cases.Fold().String(norm.NFC.String(*name))
	uuid, ok := e.artists[k]
	if !ok {
		uuid = cdb.NewUUID()
		e.artists[k] = uuid
		e.lib.Artists = append(e.lib.Artists, cdb.Artist{Name: name, Uuid: uuid})
	}
	return &uuid
}

// ! Album is one per name and artist. Without an artist, apart tells albums of the same name from each other.
func (e *Entities) Album(name, artist *string, apart string) *string {
	if name == nil {
		return nil
	}
	by := e.Artist(artist)
	k := apart + "\x00" + *name
	if by != nil {
		k = *by + "\x00" + *name
	}
	uuid, ok := e.albums[k]
	if !ok {
		uuid = cdb.NewUUID()
		e.albums[k] = uuid
		e.lib.Albums = append(e.lib.Albums, cdb.Album{ArtistUuid: by, Name: name, Uuid: uuid})
	}
	return &uuid
}

// ! Tree puts playlists after their parents, as they must be saved. One whose parent is missing goes to the top, and so
// ! does one that is inside itself.
func Tree(lists []cdb.CatalogPlaylist) []cdb.CatalogPlaylist {
	parents := map[string]string{}
	for _, p := range lists {
		parents[p.Uuid] = ""
	}
	for _, p := range lists {
		if _, ok := parents[OrEmpty(p.ParentUuid)]; ok {
			parents[p.Uuid] = *p.ParentUuid
		}
	}
	for _, p := range lists {
		if inside(p.Uuid, parents) {
			parents[p.Uuid] = ""
		}
	}
	children := map[string][]cdb.CatalogPlaylist{}
	for _, p := range lists {
		parent := parents[p.Uuid]
		p.ParentUuid = nil
		if parent != "" {
			p.ParentUuid = &parent
		}
		children[parent] = append(children[parent], p)
	}
	out := make([]cdb.CatalogPlaylist, 0, len(lists))
	var walk func(parent string)
	walk = func(parent string) {
		for _, p := range children[parent] {
			out = append(out, p)
			walk(p.Uuid)
		}
	}
	walk("")
	return out
}

func inside(uuid string, parents map[string]string) bool {
	seen := map[string]bool{}
	for p := parents[uuid]; p != "" && !seen[p]; p = parents[p] {
		if p == uuid {
			return true
		}
		seen[p] = true
	}
	return false
}

// ! Number counts the positions of playlists in each folder from 1.
func Number(lists []cdb.CatalogPlaylist) {
	last := map[string]int64{}
	for i := range lists {
		parent := OrEmpty(lists[i].ParentUuid)
		last[parent]++
		lists[i].Position = last[parent]
	}
}

// ! Rating turns a rating out of best into one out of 100, keeping half stars. The least is half a star, since 1 to 5
// ! are whole stars in older libraries.
func Rating(rating, best int64) *int64 {
	if rating <= 0 {
		return nil
	}
	return new(max(cdb.RatingPerStar/2, (2*bestRating*min(rating, best)+best)/(2*best)))
}

func Positive(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

func Text(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

func OrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func Timestamp(t time.Time) *cdb.Time {
	if t.IsZero() {
		return nil
	}
	return new(cdb.NewTime(t))
}

func Day(t time.Time) *cdb.Time {
	if t.IsZero() {
		return nil
	}
	return Timestamp(t.UTC().Truncate(24 * time.Hour))
}

// ! Describe names a track for a person.
func Describe(artist, title, file string) string {
	d := cmp.Or(title, "(untitled)")
	if artist != "" {
		d = artist + " - " + d
	}
	if file != "" {
		d += " (" + file + ")"
	}
	return d
}

// ! FileURI can have an id of the library in the file as its fragment.
func FileURI(p, id string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Fragment: id, Path: p, Scheme: "file"}).String()
}

func URIPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", errors.Wrap(err, "file uri")
	}
	p := filepath.FromSlash(u.Path)
	if rest := strings.TrimPrefix(p, string(filepath.Separator)); filepath.VolumeName(rest) != "" {
		return rest, nil
	}
	return p, nil
}
