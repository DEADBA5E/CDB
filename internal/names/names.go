// ! Package names compares file names as the volumes of DJ libraries do, ignoring case and Unicode
// ! normal form.
package names

import (
	"io/fs"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// ! Below matches names after normalizing them to NFC and folding case, and returns the rest of p
// ! as written, so it still names the file on filesystems that don't normalize. Both paths use
// ! slashes; the rest is false when p is root itself, outside it, or not a valid relative path.
func Below(root, p string) (string, bool) {
	if root == "" || p == "" {
		return "", false
	}
	rs, ps := strings.Split(strings.TrimSuffix(root, "/"), "/"), strings.Split(p, "/")
	if len(ps) <= len(rs) {
		return "", false
	}
	for i, r := range rs {
		if !Same(r, ps[i]) {
			return "", false
		}
	}
	rel := strings.Join(ps[len(rs):], "/")
	return rel, fs.ValidPath(rel)
}

func Same(a, b string) bool {
	return a == b || strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}

// ! Key is the same for names that Same matches.
func Key(name string) string {
	return strings.ToLower(norm.NFC.String(name))
}
