package cdbtest

import "encoding/binary"

// ! Tags is an exportExt.pdb with My Tag 77 on the tracks with these ids, and nothing else.
func Tags(ids ...uint32) []byte {
	const flagData, flagIndex, header, page, row, tagged = 0x24, 0x64, 0x28, 4096, 16, 4
	le := binary.LittleEndian
	b := make([]byte, 3*page)
	for i, v := range []uint32{0, page, 1, 3, 1, 2, 0, tagged, 3, 1, 2} {
		le.PutUint32(b[4*i:], v)
	}
	index, data := b[page:2*page], b[2*page:]
	for i, p := range [][]byte{index, data} {
		le.PutUint32(p[4:], uint32(i+1))
		le.PutUint32(p[8:], tagged)
		le.PutUint32(p[12:], uint32(i+2))
	}
	index[0x1b] = flagIndex
	n := uint32(len(ids))
	le.PutUint32(data[0x18:], flagData<<24|n<<13|n)
	le.PutUint16(data[page-4:], 1<<n-1)
	for i, id := range ids {
		le.PutUint16(data[page-6-2*i:], uint16(i*row))
		le.PutUint32(data[header+i*row+4:], id)
		le.PutUint32(data[header+i*row+8:], 77)
	}
	return b
}
