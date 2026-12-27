package onelib

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"math"
	"path"
	"strings"
	"syscall"
	"time"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
)

const (
	CatalogKind   = "onelibrary"
	CueHot        = anlz.KindHot
	CueMemory     = anlz.KindMemory
	LibraryPath   = "PIONEER/rekordbox/exportLibrary.db"
	Provider      = "rekordbox"
	artworkKind   = "artwork"
	dateFormat    = "2006-01-02"
	thumbnailKind = "thumbnail"
)

//go:embed defaults.json
var defaultsJSON []byte

type storedTable struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

type defaults struct {
	Schema []string               `json:"schema"`
	Tables map[string]storedTable `json:"tables"`
}

func loadDefaults() (defaults, error) {
	var d defaults
	dec := json.NewDecoder(bytes.NewReader(defaultsJSON))
	dec.UseNumber()
	return d, errors.Wrap(dec.Decode(&d), "onelib: defaults")
}

func fromStored(s storedTable) *Table {
	t := &Table{Columns: s.Columns}
	for _, vals := range s.Rows {
		r := Row{}
		for i, c := range s.Columns {
			if i < len(vals) {
				r[c] = normalize(vals[i])
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func normalize(v any) any {
	switch x := v.(type) {
	case int:
		return int64(x)
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
	case []byte:
		return string(x)
	}
	return v
}

func str(v any) *string {
	switch x := v.(type) {
	case string:
		return &x
	case []byte:
		s := string(x)
		return &s
	}
	return nil
}

func text(v any) *string {
	if s := str(v); s != nil && *s != "" {
		return s
	}
	return nil
}

func num(v any) *int64 {
	if i, ok := normalize(v).(int64); ok {
		return &i
	}
	return nil
}

func id(v any) int64 {
	if i := num(v); i != nil {
		return *i
	}
	return 0
}

func val[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func date(v any) *cdb.Time {
	s := str(v)
	if s == nil {
		return nil
	}
	t, err := time.Parse(dateFormat, *s)
	if err != nil {
		return nil
	}
	ct := cdb.NewTime(t)
	return &ct
}

func formatDate(t *cdb.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(dateFormat)
}

func devicePath(p string) string {
	return "/" + strings.TrimPrefix(p, "/")
}

func libraryPath(p string) string {
	return strings.TrimPrefix(p, "/")
}

func thumbnailPath(p string) string {
	ext := path.Ext(p)
	return strings.TrimSuffix(p, ext) + "_m" + ext
}

func mime(p string) *string {
	m := map[string]string{".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".png": "image/png"}[strings.ToLower(path.Ext(p))]
	if m == "" {
		return nil
	}
	return &m
}

func fileType(p string) int64 {
	switch strings.ToLower(path.Ext(p)) {
	case ".mp3":
		return 1
	case ".aac", ".m4a", ".mp4":
		return 4
	case ".flac", ".fla":
		return 5
	case ".alac":
		return 6
	case ".wav":
		return 11
	case ".aif", ".aiff":
		return 12
	}
	return 0
}

// ! noFile are the errors of a path that can't lead to a file, unlike those of a drive that can't be read.
var noFile = []error{fs.ErrInvalid, fs.ErrNotExist, syscall.EINVAL, syscall.EISDIR, syscall.ENAMETOOLONG, syscall.ENOTDIR}

// ! readFile is nil for a file that isn't on the drive, or whose path is damaged.
func readFile(files fs.FS, p string) ([]byte, error) {
	if files == nil || !fs.ValidPath(p) {
		return nil, nil
	}
	b, err := fs.ReadFile(files, p)
	if errors.IsAny(err, noFile...) {
		return nil, nil
	}
	return b, errors.Wrap(err, "onelib")
}

func sha(data []byte) *string {
	sum := sha256.Sum256(data)
	s := hex.EncodeToString(sum[:])
	return &s
}

func ptr[T any](v T) *T {
	return &v
}
