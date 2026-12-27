package pdb

import (
	"slices"

	"github.com/cockroachdb/errors"
)

const (
	flagData      = 0x24
	flagIndex     = 0x64
	flagRewritten = 0x34
	groupRows     = 16
	groupSize     = 0x24
	groupTail     = 4
	headerSize    = 0x28
	heapSize      = pageSize - headerSize
	maxTrack      = (heapSize - 2*2 - groupTail) / 2 &^ 3
	noPage        = 0x03ffffff
	pageSize      = 4096
)

var (
	sequences = map[int]uint32{
		tracks: 21, genres: 16, artists: 15, albums: 17, keys: 18, colors: 2, histories: 24, historyEntries: 25, artwork: 20, columns: 3, sortMenu: 4, trackMenu: 5, info: 19,
	}

	// ! unsorted: the order in which rekordbox sets aside each table's next page
	spares = []int{info, colors, columns, sortMenu, trackMenu, artists, genres, albums, keys, tracks, artwork, playlistTree, playlistEntries}
)

type page struct {
	index uint32
	lone  bool
	next  uint32
	rows  [][]byte
	seq   uint32
	table int
}

// ! A slot that isn't live is a deleted row. Players skip the first row of a track page, so rekordbox's
// ! have a deleted copy of a track there, and ours do too.
type slot struct {
	data []byte
	live bool
}

func assemble(tables [][][]byte) ([]byte, error) {
	var pages []*page
	type span struct{ first, last, spare uint32 }
	spans := make([]span, len(tables))
	last := make([]*page, len(tables))
	next := uint32(1)
	add := func(table int, rows [][]byte) *page {
		p := &page{index: next, rows: rows, seq: 1, table: table}
		if seq, ok := sequences[table]; ok && (len(rows) > 0 || table == tracks || table == info) {
			p.seq = seq
		}
		next++
		pages = append(pages, p)
		return p
	}
	for table, rows := range tables {
		first := add(table, nil)
		spans[table], last[table] = span{first: first.index, last: first.index}, first
		chunks, err := chunk(table, rows)
		if err != nil {
			return nil, err
		}
		for _, c := range chunks {
			p := add(table, c)
			last[table].next = p.index
			spans[table].last, last[table] = p.index, p
		}
		if len(chunks) == 0 {
			first.lone, first.next, spans[table].spare = true, next, next
			next++
		}
	}
	count := next
	order := slices.Clone(spares)
	for table := range tables {
		if !slices.Contains(order, table) {
			order = append(order, table)
		}
	}
	for _, table := range order {
		if len(tables[table]) > 0 {
			last[table].next, spans[table].spare = next, next
			next++
		}
	}
	out := make([]byte, int(count)*pageSize)
	le.PutUint32(out[4:], pageSize)
	le.PutUint32(out[8:], uint32(len(tables)))
	le.PutUint32(out[12:], next)
	le.PutUint32(out[16:], 5)
	newest := sequences[tracks]
	for _, p := range pages {
		newest = max(newest, p.seq)
	}
	le.PutUint32(out[20:], newest+2)
	for table, s := range spans {
		copy(out[28+16*table:], numbers(uint32(table), s.spare, s.first, s.last))
	}
	for _, p := range pages {
		p.write(out[int(p.index)*pageSize:][:pageSize])
	}
	return out, nil
}

func chunk(table int, rows [][]byte) ([][][]byte, error) {
	var out [][][]byte
	slots, used := 0, 0
	for _, r := range rows {
		if len(r)+2+groupTail > heapSize {
			return nil, errors.Newf("pdb: a row of table %d has %d bytes, which don't fit in a page", table, len(r))
		}
		full := used+len(r)+2*(slots+1)+groupTail*((slots+groupRows)/groupRows) > heapSize
		if len(out) == 0 || full {
			out, slots, used = append(out, nil), 0, 0
			if table == tracks || table == info {
				slots, used = 1, len(deleted(table, r))
			}
		}
		out[len(out)-1] = append(out[len(out)-1], r)
		slots++
		used += len(r)
	}
	return out, nil
}

func (p *page) write(b []byte) {
	le.PutUint32(b[0x04:], p.index)
	le.PutUint32(b[0x08:], uint32(p.table))
	le.PutUint32(b[0x0c:], p.next)
	le.PutUint32(b[0x10:], p.seq)
	if len(p.rows) == 0 {
		p.writeIndex(b)
		return
	}
	var slots []slot
	flags := byte(flagData)
	if p.table == tracks || p.table == info {
		slots, flags = append(slots, slot{data: deleted(p.table, p.rows[0])}), flagRewritten
	}
	for _, r := range p.rows {
		slots = append(slots, slot{data: r, live: true})
	}
	used := 0
	for i, s := range slots {
		at := headerSize + used
		copy(b[at:], s.data)
		if s.live && (p.table == tracks || p.table == artists || p.table == albums) {
			le.PutUint16(b[at+2:], uint16(i)<<5)
		}
		end := pageSize - i/groupRows*groupSize
		bit := uint16(1) << (i % groupRows)
		le.PutUint16(b[end-6-2*(i%groupRows):], uint16(used))
		if s.live {
			le.PutUint16(b[end-4:], le.Uint16(b[end-4:])|bit)
		}
		le.PutUint16(b[end-2:], le.Uint16(b[end-2:])|bit)
		used += len(s.data)
	}
	counts := uint32(len(slots)) | uint32(len(p.rows))<<13
	b[0x18], b[0x19], b[0x1a], b[0x1b] = byte(counts), byte(counts>>8), byte(counts>>16), flags
	le.PutUint16(b[0x1c:], uint16(heapSize-used-2*len(slots)-groupTail*((len(slots)+groupRows-1)/groupRows)))
	le.PutUint16(b[0x1e:], uint16(used))
	le.PutUint16(b[0x20:], uint16(len(slots)))
}

func deleted(table int, live []byte) []byte {
	b := slices.Clone(live)
	b[2] = 0
	if table == tracks {
		le.PutUint32(b[0x1c:], 0)
		return b
	}
	const nameAt = 0x1e
	le.PutUint32(b[4:], 0)
	clear(b[nameAt:])
	b[nameAt] = 3
	return b[:min(len(b), 40)]
}

// ! writeIndex fills the page without rows that each table starts with.
func (p *page) writeIndex(b []byte) {
	const filler, recent = 0x1ffffff8, 0x1fff
	b[0x1b] = flagIndex
	leads := p.next
	special := p.table == tracks || p.table == info
	heap := b[headerSize:]
	for at := 0; at+4 <= len(heap)-20; at += 4 {
		le.PutUint32(heap[at:], filler)
	}
	if p.lone {
		leads, special = noPage, false
	}
	le.PutUint16(b[0x24:], 0x03ec)
	le.PutUint16(b[0x20:], recent)
	le.PutUint16(b[0x22:], recent)
	copy(heap, numbers(p.index, leads, noPage, 0, 0x1fff0000))
	if !special {
		return
	}
	le.PutUint16(b[0x26:], 1)
	entry := p.next << 3
	if p.table == tracks {
		const flags = 3
		le.PutUint16(b[0x20:], 1)
		le.PutUint16(b[0x22:], 0)
		entry |= flags
	}
	copy(heap[16:], numbers(0x1fff0001, entry))
}
