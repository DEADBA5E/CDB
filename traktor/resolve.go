package traktor

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/DEADBA5E/CDB/internal/names"
	"github.com/cockroachdb/errors"
)

// ! A Map moves the files below Old to New. An Old that starts with "/" matches a path on any volume,
// ! such as /Users/dj/Music; any other Old starts with the volume's name, such as "My Disk/Music".
type Map struct {
	New string
	Old string
}

// ! Options say where an import finds the files of a collection, which can outlive the disks it
// ! names. Root is the library folder: track paths are saved relative to it. The first of Maps that
// ! matches an entry's path moves it; a path no map matches is looked for as written, and then on
// ! its volume as macOS mounts it, below /Volumes.
type Options struct {
	Maps []Map
	Root string
}

var volumes = "/Volumes"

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
				return filepath.Clean(filepath.FromSlash(m.New))
			}
			return filepath.Join(filepath.FromSlash(m.New), filepath.FromSlash(rest))
		}
	}
	written := filepath.Clean(filepath.FromSlash(l.written()))
	if l.Volume == "" || drive(l.Volume) || exists(written) {
		return written
	}
	if mounted := filepath.Join(volumes, l.Volume, written); exists(mounted) {
		return mounted
	}
	return written
}

// ! written is the entry's path as the collection names it, with the drive of a Windows volume.
func (l Location) written() string {
	if p := l.Path(); p != "" && drive(l.Volume) {
		return l.Volume + p
	}
	return l.Path()
}

func drive(volume string) bool {
	return len(volume) == 2 && volume[1] == ':' && ('A' <= volume[0] && volume[0] <= 'Z' || 'a' <= volume[0] && volume[0] <= 'z')
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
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
		if !names.Same(r, ps[i]) {
			return "", false
		}
	}
	return strings.Join(ps[len(rs):], "/"), true
}

// ! relPath is file's path below root, with slashes, or false when it is elsewhere.
func relPath(root, file string) (string, bool) {
	return names.Below(filepath.ToSlash(root), filepath.ToSlash(file))
}

// ! regularFile reports a file's size, following links, and false when there is no such file.
func regularFile(file string) (int64, bool) {
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	return st.Size(), true
}
