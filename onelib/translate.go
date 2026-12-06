package onelib

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
)

const (
	Engine      = "rekordbox"
	LibraryPath = "PIONEER/rekordbox/exportLibrary.db"
	dateFormat  = "2006-01-02"
	ns          = "onelibrary"
)

//go:embed defaults.json
var defaultsJSON []byte

type listTable struct {
	id        string
	itemList  string
	itemRef   string
	items     string
	kind      string
	parent    string
	sequenced bool
	table     string
}

// ! unsorted: import and export order of OneLibrary's tables
var listTables = []listTable{
	{id: "playlist_id", itemList: "playlist_id", itemRef: "content_id", items: "playlist_content", kind: cdb.PlaylistPlaylist, parent: "playlist_id_parent", sequenced: true, table: "playlist"},
	{id: "history_id", itemList: "history_id", itemRef: "content_id", items: "history_content", kind: cdb.PlaylistHistory, parent: "history_id_parent", sequenced: true, table: "history"},
	{id: "myTag_id", itemList: "myTag_id", itemRef: "content_id", items: "myTag_content", kind: cdb.PlaylistTag, parent: "myTag_id_parent", table: "myTag"},
	{id: "hotCueBankList_id", itemList: "hotCueBankList_id", itemRef: "cue_id", items: "hotCueBankList_cue", kind: cdb.PlaylistHotCues, parent: "hotCueBankList_id_parent", sequenced: true, table: "hotCueBankList"},
}

var anlzExts = []string{".DAT", ".EXT", ".2EX"}

type storedTable struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

type catalogExt struct {
	Albums  []string               `json:"albums,omitempty"`
	Artists []string               `json:"artists,omitempty"`
	Schema  []string               `json:"schema"`
	Tables  map[string]storedTable `json:"tables"`
}

type defaults struct {
	Schema []string               `json:"schema"`
	Tables map[string]storedTable `json:"tables"`
}

func loadDefaults() (defaults, error) {
	var d defaults
	err := decode(defaultsJSON, &d)
	for name, t := range d.Tables {
		d.Tables[name] = normalizeStored(t)
	}
	return d, errors.Wrap(err, "onelib: defaults")
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

func normalizeStored(t storedTable) storedTable {
	for _, r := range t.Rows {
		for i, v := range r {
			r[i] = normalize(v)
		}
	}
	return t
}

func handled(name string) bool {
	switch name {
	case "album", "artist", "content", "cue", "recommendedLike":
		return true
	}
	for _, l := range listTables {
		if name == l.table || name == l.items {
			return true
		}
	}
	return false
}

func normalize(v any) any {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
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

func equal(a, b any) bool {
	return normalize(a) == normalize(b)
}

func toStored(t *Table) storedTable {
	s := storedTable{Columns: t.Columns, Rows: [][]any{}}
	for _, r := range t.Rows {
		vals := make([]any, len(t.Columns))
		for i, c := range t.Columns {
			vals[i] = normalize(r[c])
		}
		s.Rows = append(s.Rows, vals)
	}
	return s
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

func residual(orig, derived Row) Row {
	out := Row{}
	for c, v := range orig {
		if dv, ok := derived[c]; !ok || !equal(v, dv) {
			out[c] = normalize(v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func readResidual(ext *string) (Row, error) {
	var r Row
	if _, err := cdb.ExtGet(ext, ns, &r); err != nil {
		return nil, err
	}
	for c, v := range r {
		r[c] = normalize(v)
	}
	return r, nil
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

func assignIDs(n int, pin func(i int) (int64, bool)) []int64 {
	ids := make([]int64, n)
	pinned := make([]bool, n)
	used := map[int64]bool{}
	var top int64
	for i := range n {
		if v, ok := pin(i); ok {
			ids[i], pinned[i], used[v] = v, true, true
			top = max(top, v)
		}
	}
	for i := range n {
		if pinned[i] {
			continue
		}
		v := int64(i + 1)
		if used[v] {
			v = top + 1
		}
		ids[i], used[v] = v, true
		top = max(top, v)
	}
	return ids
}

func pinFrom(residuals []Row, col string) func(int) (int64, bool) {
	return func(i int) (int64, bool) {
		if residuals[i] == nil {
			return 0, false
		}
		v, ok := residuals[i][col]
		if !ok {
			return 0, false
		}
		return id(v), true
	}
}

func itoa(i int64) string {
	return strconv.FormatInt(i, 10)
}
