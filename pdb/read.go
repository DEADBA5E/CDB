package pdb

import (
	"cmp"
	"slices"
	"unicode/utf16"

	"github.com/DEADBA5E/CDB/onelib"
	"github.com/cockroachdb/errors"
)

const (
	ExtPath = "PIONEER/rekordbox/exportExt.pdb"

	countBits = 13
	countMask = 1<<countBits - 1
	tagged    = 4
	taggedID  = 4
	taggedRow = 16
	wordSize  = 4
)

// ! Read returns what an export needs of an export.pdb that a player may have changed: its tracks, pictures and
// ! play histories, in the tables and columns that OneLibrary has for them.
func Read(b []byte) (onelib.Tables, error) {
	t := onelib.Tables{Tables: map[string]*onelib.Table{"content": {}, "history": {}, "history_content": {}, "image": {}}}
	add := func(name string, r onelib.Row) { t.Tables[name].Rows = append(t.Tables[name].Rows, r) }
	for _, table := range []struct {
		id   int
		read func(p []byte, at int) error
		size int
	}{
		{id: tracks, read: func(p []byte, at int) error {
			r := onelib.Row{"content_id": number(p, at+0x48), "fileSize": number(p, at+0x10)}
			for i, name := range map[int]string{strAnalysis: "analysisDataFilePath", strFileName: "fileName", strFilePath: "path"} {
				s, err := decode(p, at+int(le.Uint16(p[at+stringsAt+2*i:])))
				if err != nil {
					return err
				}
				r[name] = s
			}
			add("content", r)
			return nil
		}, size: trackFixed},
		{id: artwork, read: func(p []byte, at int) error {
			s, err := decode(p, at+wordSize)
			add("image", onelib.Row{"image_id": number(p, at), "path": s})
			return err
		}, size: wordSize},
		{id: histories, read: func(p []byte, at int) error {
			s, err := decode(p, at+wordSize)
			add("history", onelib.Row{"history_id": number(p, at), "name": s})
			return err
		}, size: wordSize},
		{id: historyEntries, read: func(p []byte, at int) error {
			add("history_content", onelib.Row{"content_id": number(p, at), "history_id": number(p, at+wordSize), "sequenceNo": number(p, at+2*wordSize)})
			return nil
		}, size: 3 * wordSize},
	} {
		if err := each(b, true, table.id, table.size, func(p []byte, _, at int) error { return table.read(p, at) }); err != nil {
			return onelib.Tables{}, err
		}
	}
	slices.SortStableFunc(t.Tables["history_content"].Rows, func(a, b onelib.Row) int {
		return cmp.Or(cmp.Compare(a["history_id"].(int64), b["history_id"].(int64)), cmp.Compare(a["sequenceNo"].(int64), b["sequenceNo"].(int64)))
	})
	return t, nil
}

// ! Retag makes the My Tags in an exportExt.pdb follow tracks to their new ids. Tracks that have none lose their tags.
func Retag(ext []byte, ids map[int64]int64) ([]byte, error) {
	out := slices.Clone(ext)
	err := each(out, true, tagged, taggedRow, func(p []byte, slot, at int) error {
		if id, ok := ids[number(p, at+taggedID)]; ok {
			le.PutUint32(p[at+taggedID:], uint32(id))
			return nil
		}
		present := pageSize - slot/groupRows*groupSize - groupTail
		le.PutUint16(p[present:], le.Uint16(p[present:])&^(1<<(slot%groupRows)))
		counts := (le.Uint32(p[0x18:])&0xffffff - 1<<countBits) | uint32(p[0x1b])<<24
		le.PutUint32(p[0x18:], counts)
		return nil
	})
	return out, err
}

func number(p []byte, at int) int64 { return int64(le.Uint32(p[at:])) }

var errNoTable = errors.New("no such table")

// ! each visits the live rows of a table in the order of its pages. Unless it is strict, a table that is missing or
// ! whose pages lead nowhere ends there.
func each(b []byte, strict bool, table, size int, visit func(p []byte, slot, at int) error) error {
	if len(b) < pageSize || le.Uint32(b[4:]) != pageSize || len(b)%pageSize != 0 {
		return errors.New("pdb: not a rekordbox database")
	}
	const spans, spanSize = 28, 16
	count, pages := int(le.Uint32(b[8:])), len(b)/pageSize
	if spans+spanSize*count > pageSize {
		return errors.Newf("pdb: %d tables don't fit", count)
	}
	for i := range count {
		span := b[spans+spanSize*i:]
		if int(le.Uint32(span)) != table {
			continue
		}
		at, last := int(le.Uint32(span[8:])), int(le.Uint32(span[12:]))
		for range pages {
			if at <= 0 || at >= pages || int(le.Uint32(b[at*pageSize+8:])) != table {
				if !strict {
					return nil
				}
				return errors.Newf("pdb: table %d has no page %d", table, at)
			}
			p := b[at*pageSize:][:pageSize]
			if err := errors.Wrapf(live(p, size, visit), "pdb: page %d", at); err != nil {
				return err
			}
			if at == last {
				return nil
			}
			at = int(le.Uint32(p[0x0c:]))
		}
		if !strict {
			return nil
		}
		return errors.Newf("pdb: table %d has no end", table)
	}
	if !strict {
		return nil
	}
	return errors.Newf("pdb: %w: %d", errNoTable, table)
}

func live(p []byte, size int, visit func(p []byte, slot, at int) error) error {
	if p[0x1b]&0x40 != 0 {
		return nil
	}
	slots := int(le.Uint16(p[0x18:])) & countMask
	if headerSize+(slots+groupRows-1)/groupRows*groupSize > pageSize {
		return errors.Newf("%d rows don't fit", slots)
	}
	for i := range slots {
		end := pageSize - i/groupRows*groupSize
		if le.Uint16(p[end-groupTail:])&(1<<(i%groupRows)) == 0 {
			continue
		}
		at := headerSize + int(le.Uint16(p[end-6-2*(i%groupRows):]))
		if at+size > pageSize {
			return errors.Newf("row %d is cut short", i)
		}
		if err := visit(p, i, at); err != nil {
			return err
		}
	}
	return nil
}

func decode(p []byte, at int) (string, error) {
	broken := errors.Newf("broken string at %d", at)
	if at < 0 || at+1 > len(p) {
		return "", broken
	}
	if p[at]&1 == 1 {
		n := int(p[at] >> 1)
		if n < 1 || at+n > len(p) {
			return "", broken
		}
		return string(p[at+1 : at+n]), nil
	}
	if at+4 > len(p) {
		return "", broken
	}
	n := int(le.Uint16(p[at+1:]))
	if n < 4 || at+n > len(p) {
		return "", broken
	}
	body := p[at+4 : at+n]
	if p[at] == 0x40 {
		return string(body), nil
	}
	u := make([]uint16, len(body)/2)
	for i := range u {
		u[i] = le.Uint16(body[2*i:])
	}
	return string(utf16.Decode(u)), nil
}
