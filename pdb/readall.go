package pdb

import (
	"cmp"
	"slices"

	"github.com/DEADBA5E/CDB/onelib"
	"github.com/cockroachdb/errors"
)

// ! farNames marks a row of artists or albums whose name is too far away for a byte.
const farNames = 0x04

const (
	infoFixed  = 12
	switchedOn = "ON"
)

var (
	trackBytes   = map[int]string{0x58: "color_id", 0x59: "rating", 0x5a: "fileType"}
	trackNumbers = map[int]string{
		0x08: "samplingRate", 0x0c: "artist_id_composer", 0x10: "fileSize", 0x14: "masterContentId", 0x18: "masterDbId",
		0x1c: "image_id", 0x20: "key_id", 0x24: "artist_id_originalArtist", 0x28: "label_id", 0x2c: "artist_id_remixer",
		0x30: "bitrate", 0x34: "trackNo", 0x38: "bpmx100", 0x3c: "genre_id", 0x40: "album_id", 0x44: "artist_id_artist", 0x48: "content_id",
	}
	trackShorts   = map[int]string{0x4c: "discNo", 0x4e: "djPlayCount", 0x50: "releaseYear", 0x52: "bitDepth", 0x54: "length"}
	trackSwitches = map[int]string{strShared: "isKuvoDeliverStatusOn", strAutoload: "isHotCueAutoLoadOn"}
	trackWords    = map[int]string{
		strAdded: "dateAdded", strReleased: "releaseDate", strMix: "subtitle", strAnalysis: "analysisDataFilePath", strComment: "djComment",
		strTitle: "title", strFileName: "fileName", strFilePath: "path",
	}
)

type field struct {
	at   int
	name string
}

// ! ReadAll returns the whole library in an export.pdb, in the tables and columns that OneLibrary has for it. Text that
// ! is damaged is left empty, and a table whose pages lead nowhere ends there.
func ReadAll(b []byte) (onelib.Tables, error) {
	t, _, err := readAll(b, false)
	return t, err
}

// ! texts reads strings, and counts those that are damaged.
type texts struct{ damaged int }

// ! readAll fails, if it is strict, where ReadAll returns part of a table. Only the tracks must be there. It counts the
// ! damaged strings.
func readAll(b []byte, strict bool) (onelib.Tables, int, error) {
	var s texts
	visit := func(table, size int, f func(p []byte, slot, at int) error) error {
		err := each(b, strict, table, size, f)
		if table != tracks && errors.Is(err, errNoTable) {
			return nil
		}
		return err
	}
	t := onelib.Tables{Tables: map[string]*onelib.Table{}}
	at := func(ofs int) func(p []byte, row int) int { return func(_ []byte, row int) int { return row + ofs } }
	near := func(short, long int) func(p []byte, row int) int {
		return func(p []byte, row int) int {
			if le.Uint16(p[row:])&farNames != 0 {
				return row + int(le.Uint16(p[row+long:]))
			}
			return row + int(p[row+short])
		}
	}
	for _, table := range []struct {
		id      int
		name    string
		numbers []field
		size    int
		text    func(p []byte, row int) int
		textAs  string
	}{
		{id: albums, name: "album", numbers: []field{{at: 0x08, name: "artist_id"}, {at: 0x0c, name: "album_id"}}, size: 0x18, text: near(0x15, 0x16), textAs: "name"},
		{id: artists, name: "artist", numbers: []field{{at: 0x04, name: "artist_id"}}, size: 0x0c, text: near(0x09, 0x0a), textAs: "name"},
		{id: artwork, name: "image", numbers: []field{{at: 0, name: "image_id"}}, size: 0x05, text: at(0x04), textAs: "path"},
		{id: genres, name: "genre", numbers: []field{{at: 0, name: "genre_id"}}, size: 0x05, text: at(0x04), textAs: "name"},
		{id: histories, name: "history", numbers: []field{{at: 0, name: "history_id"}}, size: 0x05, text: at(0x04), textAs: "name"},
		{id: historyEntries, name: "history_content", numbers: []field{{at: 0, name: "content_id"}, {at: 0x04, name: "history_id"}, {at: 0x08, name: "sequenceNo"}}, size: 0x0c},
		{id: keys, name: "key", numbers: []field{{at: 0, name: "key_id"}}, size: 0x09, text: at(0x08), textAs: "name"},
		{id: labels, name: "label", numbers: []field{{at: 0, name: "label_id"}}, size: 0x05, text: at(0x04), textAs: "name"},
		{id: playlistEntries, name: "playlist_content", numbers: []field{{at: 0, name: "sequenceNo"}, {at: 0x04, name: "content_id"}, {at: 0x08, name: "playlist_id"}}, size: 0x0c},
		{
			id: playlistTree, name: "playlist", numbers: []field{{at: 0, name: "playlist_id_parent"}, {at: 0x08, name: "sequenceNo"}, {at: 0x0c, name: "playlist_id"}, {at: 0x10, name: "attribute"}},
			size: 0x15, text: at(0x14), textAs: "name",
		},
	} {
		out := &onelib.Table{}
		t.Tables[table.name] = out
		if err := visit(table.id, table.size, func(p []byte, _, row int) error {
			r := onelib.Row{}
			for _, f := range table.numbers {
				r[f.name] = number(p, row+f.at)
			}
			if table.text != nil {
				r[table.textAs] = s.readable(p, table.text(p, row))
			}
			out.Rows = append(out.Rows, r)
			return nil
		}); err != nil {
			return onelib.Tables{}, 0, err
		}
	}
	colored, content := &onelib.Table{}, &onelib.Table{}
	t.Tables["color"], t.Tables["content"] = colored, content
	err := visit(colors, 0x09, func(p []byte, _, row int) error {
		colored.Rows = append(colored.Rows, onelib.Row{"color_id": int64(le.Uint16(p[row+0x05:])), "name": s.readable(p, row+0x08)})
		return nil
	})
	if err != nil {
		return onelib.Tables{}, 0, err
	}
	property := &onelib.Table{}
	t.Tables["property"] = property
	if err := visit(info, infoFixed, func(p []byte, _, row int) error {
		property.Rows = append(property.Rows, onelib.Row{"deviceName": s.deviceName(p, row)})
		return nil
	}); err != nil {
		return onelib.Tables{}, 0, err
	}
	err = visit(tracks, trackFixed, func(p []byte, _, row int) error {
		content.Rows = append(content.Rows, s.trackRow(p, row))
		return nil
	})
	for _, name := range []string{"history_content", "playlist_content"} {
		slices.SortStableFunc(t.Tables[name].Rows, func(x, y onelib.Row) int { return cmp.Compare(x["sequenceNo"].(int64), y["sequenceNo"].(int64)) })
	}
	return t, s.damaged, errors.Wrap(err, "pdb: tracks")
}

// ! deviceName follows two other strings, the first with two bytes after it.
func (s *texts) deviceName(p []byte, row int) string {
	at := row + infoFixed
	for _, gap := range []int{2, 0} {
		if at >= len(p) || p[at]&1 == 0 {
			s.damaged++
			return ""
		}
		at += int(p[at]>>1) + gap
	}
	return s.readable(p, at)
}

func (s *texts) trackRow(p []byte, row int) onelib.Row {
	r := onelib.Row{}
	for at, name := range trackNumbers {
		r[name] = number(p, row+at)
	}
	for at, name := range trackShorts {
		r[name] = int64(le.Uint16(p[row+at:]))
	}
	for at, name := range trackBytes {
		r[name] = int64(p[row+at])
	}
	for i, name := range trackWords {
		r[name] = ""
		if ofs := int(le.Uint16(p[row+stringsAt+2*i:])); ofs != 0 {
			r[name] = s.readable(p, row+ofs)
		}
	}
	for i, name := range trackSwitches {
		r[name] = int64(0)
		if ofs := int(le.Uint16(p[row+stringsAt+2*i:])); ofs != 0 && s.readable(p, row+ofs) == switchedOn {
			r[name] = int64(1)
		}
	}
	r["isrc"] = ""
	if ofs := int(le.Uint16(p[row+stringsAt+2*strISRC:])); ofs != 0 {
		r["isrc"] = s.isrc(p, row+ofs)
	}
	return r
}

// ! isrc reads the one string that is ASCII although it is marked as UTF-16: a 3, the code and a 0.
func (s *texts) isrc(p []byte, at int) string {
	const body, lead, wide = 4, 3, 0x90
	if at+body > len(p) || p[at] != wide {
		return s.readable(p, at)
	}
	end := at + int(le.Uint16(p[at+1:]))
	if end > len(p) || end < at+body+2 || p[at+body] != lead {
		s.damaged++
		return ""
	}
	return string(p[at+body+1 : end-1])
}

func (s *texts) readable(p []byte, at int) string {
	v, err := decode(p, at)
	if err != nil {
		s.damaged++
		return ""
	}
	return v
}
