package traktor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/cockroachdb/errors"
	"golang.org/x/text/unicode/norm"
)

// ! A Map moves the files below Old to New. An Old that starts with "/" matches a path on any volume,
// ! such as /Users/dj/Music; any other Old starts with the volume's name, such as "My Disk/Music".
type Map struct {
	New string
	Old string
}

// ! Options say where an import finds the files of a collection, which can outlive the disks it
// ! names. Root is the library folder: track paths are saved relative to it, and an entry whose file
// ! is outside it is left out. The first of Maps that matches an entry's path moves it; a path no map
// ! matches stays as it is.
type Options struct {
	Maps []Map
	Root string
}

func ParseMap(s string) (Map, error) {
	from, to, ok := strings.Cut(s, "=")
	from, to = trimSlash(from), trimSlash(to)
	if !ok || from == "" || to == "" {
		return Map{}, errors.Newf("traktor: map %q is not OLD=NEW", s)
	}
	return Map{New: to, Old: from}, nil
}

func trimSlash(p string) string {
	if len(p) > 1 {
		return strings.TrimRight(p, "/")
	}
	return p
}

// ! Resolve is where the entry's file is on this machine, after the first map that matches it.
func (o Options) Resolve(l Location) string {
	p := l.Path()
	if p == "" {
		return ""
	}
	for _, m := range o.Maps {
		from := p
		if !strings.HasPrefix(m.Old, "/") {
			from = l.Volume + p
		}
		if rest, ok := below(trimSlash(m.Old), from); ok {
			if rest == "" {
				return filepath.FromSlash(m.New)
			}
			return filepath.Join(filepath.FromSlash(m.New), filepath.FromSlash(rest))
		}
	}
	return filepath.FromSlash(p)
}

// ! below matches names after normalizing them to NFC and folding case, as macOS volumes do, and
// ! returns the rest of p as written.
func below(prefix, p string) (string, bool) {
	ps := strings.Split(p, "/")
	if prefix == "/" {
		return strings.Join(ps[1:], "/"), strings.HasPrefix(p, "/")
	}
	rs := strings.Split(prefix, "/")
	if len(ps) < len(rs) {
		return "", false
	}
	for i, r := range rs {
		if !sameName(r, ps[i]) {
			return "", false
		}
	}
	return strings.Join(ps[len(rs):], "/"), true
}

func sameName(a, b string) bool {
	return a == b || strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

func nameKey(p string) string {
	return strings.ToLower(norm.NFC.String(p))
}

// ! relPath is file's path below root, with slashes, or false when it is elsewhere.
func relPath(root, file string) (string, bool) {
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	return rel, rel != "." && fs.ValidPath(rel)
}

// ! regularFile reports a file's size, following links, and false when there is no such file.
func regularFile(file string) (int64, bool) {
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	return st.Size(), true
}
