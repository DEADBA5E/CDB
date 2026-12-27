package pdb

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/onelib"
	"github.com/cockroachdb/errors"
)

const (
	Path = "PIONEER/rekordbox/export.pdb"

	albums          = 3
	artists         = 2
	artwork         = 13
	colors          = 6
	columns         = 16
	genres          = 1
	histories       = 11
	historyEntries  = 12
	info            = 19
	keys            = 5
	labels          = 4
	playlistEntries = 8
	playlistTree    = 7
	sortMenu        = 17
	tableCount      = 20
	trackMenu       = 18
	tracks          = 0
)

const (
	maxComment = 1024
	maxName    = 250
	stringsAt  = 0x5e
	trackFixed = 0x88
)

// ! The strings of a track row, in the order the row points at them.
const (
	analysedBits   = 0x29
	contentLink    = 0x000c0700
	strAdded       = 10
	strAnalysis    = 14
	strAnalyzed    = 15
	strAutoload    = 7
	strComment     = 16
	strFileName    = 19
	strFilePath    = 20
	strISRC        = 0
	strMix         = 12
	strReleased    = 11
	strShared      = 6
	strTitle       = 17
	trackStrings   = 21
	trackStringsV3 = 3
	trackSubtype   = 0x24
)

var le = binary.LittleEndian

// ! unsorted: the order the player shows them in
var menu = []struct {
	id   uint16
	name string
}{
	{0x80, "GENRE"}, {0x81, "ARTIST"}, {0x82, "ALBUM"}, {0x83, "TRACK"}, {0x85, "BPM"}, {0x86, "RATING"}, {0x87, "YEAR"},
	{0x88, "REMIXER"}, {0x89, "LABEL"}, {0x8a, "ORIGINAL ARTIST"}, {0x8b, "KEY"}, {0x8d, "CUE"}, {0x8e, "COLOR"}, {0x92, "TIME"},
	{0x93, "BITRATE"}, {0x94, "FILE NAME"}, {0x84, "PLAYLIST"}, {0x98, "HOT CUE BANK"}, {0x95, "HISTORY"}, {0x91, "SEARCH"},
	{0x96, "COMMENTS"}, {0x8c, "DATE ADDED"}, {0x97, "DJ PLAY COUNT"}, {0x90, "FOLDER"}, {0xa1, "DEFAULT"}, {0xa2, "ALPHABET"}, {0xaa, "MATCHING"},
}

var sortRows = [][4]uint16{
	{8, 9, 0x163, 0}, {10, 11, 0x163, 0}, {13, 15, 0x163, 0}, {14, 19, 0x104, 0}, {15, 20, 0x106, 0}, {16, 21, 0x163, 0}, {18, 23, 0x163, 0},
	{2, 2, 2, 1}, {3, 3, 3, 2}, {4, 4, 1, 3}, {11, 12, 0x63, 4}, {17, 5, 0x63, 5}, {19, 22, 0x63, 6}, {20, 18, 0x63, 7}, {27, 26, 0x263, 8},
	{24, 17, 0x63, 9}, {22, 27, 0x563, 10}, {5, 6, 5, 11}, {7, 8, 0x63, 12}, {6, 7, 0x63, 13}, {1, 1, 0x63, 14}, {9, 10, 0x63, 15},
}

var trackSortRows = [][4]uint16{
	{1, 6, 1, 0}, {21, 7, 1, 0}, {14, 8, 1, 0}, {8, 9, 1, 0}, {9, 10, 1, 0}, {10, 11, 1, 0}, {15, 13, 1, 0}, {13, 15, 1, 0}, {23, 16, 1, 0},
	{25, 0, 0x100, 0}, {26, 1, 0x200, 0}, {3, 3, 0x400, 0}, {5, 4, 0x500, 0}, {6, 5, 0x600, 0}, {11, 12, 0x700, 0}, {22, 17, 0x800, 0}, {2, 2, 0x302, 0},
}

// ! Build makes an export.pdb with the same tracks, playlists and ids as a OneLibrary database.
func Build(t onelib.Tables) ([]byte, error) {
	rows := func(name string) []onelib.Row {
		if table := t.Tables[name]; table != nil {
			return table.Rows
		}
		return nil
	}
	named := func(table, id, name string, fixed int) [][]byte {
		var out [][]byte
		for _, r := range rows(table) {
			b := make([]byte, fixed)
			for at := 0; at < fixed; at += 4 {
				le.PutUint32(b[at:], u32(r[id]))
			}
			out = append(out, pad(append(b, encode(text(r[name], maxName))...)))
		}
		return out
	}
	pages := make([][][]byte, tableCount)
	for _, r := range rows("content") {
		row, err := track(r)
		if err != nil {
			return nil, err
		}
		pages[tracks] = append(pages[tracks], row)
	}
	pages[genres] = named("genre", "genre_id", "name", 4)
	pages[labels] = named("label", "label_id", "name", 4)
	pages[keys] = named("key", "key_id", "name", 8)
	pages[artwork] = named("image", "image_id", "path", 4)
	for _, r := range rows("artist") {
		b := make([]byte, 10)
		le.PutUint16(b, 0x60)
		le.PutUint32(b[4:], u32(r["artist_id"]))
		b[8], b[9] = 3, byte(len(b))
		pages[artists] = append(pages[artists], pad(append(b, encode(text(r["name"], maxName))...)))
	}
	for _, r := range rows("album") {
		b := make([]byte, 0x16)
		le.PutUint16(b, 0x80)
		le.PutUint32(b[0x08:], u32(r["artist_id"]))
		le.PutUint32(b[0x0c:], u32(r["album_id"]))
		b[0x14], b[0x15] = 3, byte(len(b))
		pages[albums] = append(pages[albums], pad(append(b, encode(text(r["name"], maxName))...)))
	}
	for _, r := range rows("color") {
		b := make([]byte, 8)
		b[4] = byte(u32(r["color_id"]))
		le.PutUint16(b[5:], uint16(u32(r["color_id"])))
		pages[colors] = append(pages[colors], pad(append(b, encode(text(r["name"], maxName))...)))
	}
	for _, r := range rows("playlist") {
		b := numbers(u32(r["playlist_id_parent"]), 0, u32(r["sequenceNo"]), u32(r["playlist_id"]), u32(r["attribute"]))
		pages[playlistTree] = append(pages[playlistTree], pad(append(b, encode(text(r["name"], maxName))...)))
	}
	for _, r := range rows("playlist_content") {
		pages[playlistEntries] = append(pages[playlistEntries], numbers(u32(r["sequenceNo"]), u32(r["content_id"]), u32(r["playlist_id"])))
	}
	pages[histories] = named("history", "history_id", "name", 4)
	for _, r := range rows("history_content") {
		pages[historyEntries] = append(pages[historyEntries], numbers(u32(r["content_id"]), u32(r["history_id"]), u32(r["sequenceNo"])))
	}
	for i, m := range menu {
		b := le.AppendUint16(nil, uint16(i+1))
		b = le.AppendUint16(b, m.id)
		pages[columns] = append(pages[columns], pad(append(b, encode("\ufffa"+m.name+"\ufffb")...)))
	}
	for table, fields := range map[int][][4]uint16{sortMenu: sortRows, trackMenu: trackSortRows} {
		for _, f := range fields {
			var b []byte
			for _, v := range f {
				b = le.AppendUint16(b, v)
			}
			pages[table] = append(pages[table], b)
		}
	}
	for _, r := range rows("property") {
		pages[info] = [][]byte{media(text(r["deviceName"], maxName), text(r["createdDate"], maxName), len(pages[tracks]))}
	}
	return assemble(pages)
}

func media(name, day string, songs int) []byte {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '_'
		}
		return r
	}, name)
	b := []byte{0x80, 0x02, 0x20, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	le.PutUint32(b[4:], uint32(songs))
	b = append(b, encode((day + "0000-00-00"[min(len(day), 10):])[:10])...)
	b = append(b, 0x19, 0x1e)
	b = append(b, encode("1000")...)
	b = append(b, encode(name[:min(len(name), 32)])...)
	return pad(append(b, make([]byte, 8)...))
}

func numbers(v ...uint32) []byte {
	var b []byte
	for _, n := range v {
		b = le.AppendUint32(b, n)
	}
	return b
}

func track(r onelib.Row) ([]byte, error) {
	b := make([]byte, trackFixed)
	le.PutUint16(b, trackSubtype)
	le.PutUint32(b[0x04:], contentLink)
	for at, name := range trackNumbers {
		le.PutUint32(b[at:], u32(r[name]))
	}
	for at, name := range trackShorts {
		le.PutUint16(b[at:], uint16(min(u32(r[name]), 0xffff)))
	}
	b[0x56] = analysedBits
	b[0x58], b[0x59], b[0x5a] = byte(u32(r["color_id"])), byte(u32(r["rating"])), byte(u32(r["fileType"]))
	le.PutUint16(b[0x5c:], trackStringsV3)
	strs, ok := trackText(r, maxTrack-len(b))
	if !ok {
		return nil, errors.Newf("pdb: the path of a track is too long: %s", text(r["path"], maxName))
	}
	at := len(b)
	for i, s := range strs {
		le.PutUint16(b[stringsAt+2*i:], uint16(at))
		b = append(b, s...)
		at += len(s)
	}
	return pad(b), nil
}

// ! trackText shortens the comment, and then the names, until they fit in a page.
func trackText(r onelib.Row, room int) (strs [][]byte, ok bool) {
	const minName = 16
	for comment, name := maxComment, maxName; name >= minName; {
		strs = make([][]byte, trackStrings)
		for i := range strs {
			strs[i] = encode("")
		}
		for i, col := range trackSwitches {
			if u32(r[col]) != 0 {
				strs[i] = encode(switchedOn)
			}
		}
		for i, col := range map[int]string{
			strAdded: "dateAdded", strReleased: "releaseDate", strMix: "subtitle", strAnalyzed: "dateAdded", strTitle: "title", strFileName: "fileName",
		} {
			strs[i] = encode(text(r[col], name))
		}
		strs[strAnalysis], strs[strFilePath] = encode(whole(r["analysisDataFilePath"])), encode(whole(r["path"]))
		strs[strComment] = encode(text(r["djComment"], comment))
		if isrc := text(r["isrc"], name); isrc != "" {
			strs[strISRC] = framed(0x90, append(append([]byte{3}, isrc...), 0))
		}
		used := 0
		for _, s := range strs {
			used += len(s)
		}
		if used <= room {
			return strs, true
		}
		if comment > 0 {
			comment /= 2
		} else {
			name /= 2
		}
	}
	return nil, false
}

func u32(v any) uint32 {
	switch n := v.(type) {
	case int64:
		return uint32(max(n, 0))
	case *int64:
		if n != nil {
			return uint32(max(*n, 0))
		}
	}
	return 0
}

func whole(v any) string {
	s, _ := v.(string)
	return s
}

func text(v any, limit int) string {
	s := whole(v)
	if limit <= 0 {
		return ""
	}
	if u := utf16.Encode([]rune(s)); len(u) > limit {
		if utf16.IsSurrogate(rune(u[limit-1])) && u[limit-1] < 0xdc00 {
			limit--
		}
		s = string(utf16.Decode(u[:limit]))
	}
	return s
}

func pad(b []byte) []byte {
	return append(b, make([]byte, -len(b)&3)...)
}

func framed(kind byte, body []byte) []byte {
	n := len(body) + 4
	return append([]byte{kind, byte(n), byte(n >> 8), 0}, body...)
}

func encode(s string) []byte {
	const maxShort = 126
	if strings.IndexFunc(s, func(r rune) bool { return r > 0x7f }) >= 0 {
		var body []byte
		for _, u := range utf16.Encode([]rune(s)) {
			body = le.AppendUint16(body, u)
		}
		return framed(0x90, body)
	}
	if len(s) > maxShort {
		return framed(0x40, []byte(s))
	}
	return append([]byte{byte((len(s)+1)<<1 | 1)}, s...)
}
