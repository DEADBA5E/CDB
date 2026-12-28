package trmd

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"io"
	"os"
	"slices"

	"github.com/cockroachdb/errors"
)

var ErrNone = errors.New("trmd: no Traktor data")

const owner = "TRAKTOR4"

// ! maxFrame bounds what a damaged size can make Find read: Traktor's data is well under a megabyte.
const maxFrame = 64 << 20

// ! ReadFile reads the Traktor data of an audio file, and is ErrNone when it has none.
func ReadFile(file string) (Analysis, error) {
	f, err := os.Open(file)
	if err != nil {
		return Analysis{}, err
	}
	defer f.Close()
	b, err := Find(f)
	if err != nil {
		return Analysis{}, err
	}
	return Decode(b)
}

// ! Find returns the data of the TRAKTOR4 PRIV frame in the ID3v2.3 or 2.4 tag that starts r, such as an MP3
// ! file, and is ErrNone when there is no such tag or frame. It undoes unsynchronization and compression, and
// ! reads the header of each frame and the owner of each PRIV frame, but no other frame.
func Find(r io.ReaderAt) ([]byte, error) {
	var h [10]byte
	if _, err := r.ReadAt(h[:], 0); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, ErrNone
		}
		return nil, err
	}
	if string(h[:3]) != "ID3" || h[3] != 3 && h[3] != 4 {
		return nil, ErrNone
	}
	version, flags := h[3], h[5]
	size, ok := syncsafe(h[6:])
	if !ok {
		return nil, damagedf("the ID3 tag's size is damaged")
	}
	t := tag{r: io.NewSectionReader(r, 10, int64(size)), size: int64(size), version: version}
	unsynced := flags&0x80 != 0
	if unsynced && version == 3 {
		t.r, t.resynced, unsynced = &forward{r: &resyncer{r: bufio.NewReader(io.NewSectionReader(r, 10, int64(size)))}}, true, false
	}
	var pos int64
	if flags&0x40 != 0 {
		var err error
		if pos, err = t.extended(); err != nil {
			return nil, err
		}
	}
	t.plain = version == 3 || t.plainSizes(pos)
	for {
		h, ok, err := t.header(pos)
		if err != nil {
			return nil, err
		}
		if !ok || !frameID(h[:4]) {
			return nil, ErrNone
		}
		id, size := string(h[:4]), t.frameSize(h)
		end := pos + 10 + int64(size)
		if !t.resynced && end > t.size {
			return nil, damagedf("frame %q runs past the end of the ID3 tag", id)
		}
		if id == "PRIV" && size <= maxFrame {
			data, ours, err := t.priv(pos+10, int64(size), h[9], unsynced)
			if err != nil || ours {
				return data, err
			}
		}
		pos = end
	}
}

// ! A tag reads the frames of an ID3 tag, after its header. The r of an unsynchronized ID3v2.3 tag is resynced,
// ! so it reads forward only, and its length is unknown: size, the length before resynchronization, is more.
type tag struct {
	plain    bool
	r        io.ReaderAt
	resynced bool
	size     int64
	version  byte
}

// ! extended is the size of the extended header, which starts the tag.
func (t tag) extended() (int64, error) {
	var b [4]byte
	if n, err := t.r.ReadAt(b[:], 0); n < len(b) {
		if errors.Is(err, io.EOF) {
			return 0, damagedf("the ID3 extended header is cut short")
		}
		return 0, err
	}
	skip := int64(binary.BigEndian.Uint32(b[:])) + 4
	if t.version == 4 {
		s, ok := syncsafe(b[:])
		if !ok || s < 6 {
			return 0, damagedf("the ID3 extended header is damaged")
		}
		skip = int64(s)
	}
	if !t.resynced && skip > t.size {
		return 0, damagedf("the ID3 extended header is damaged")
	}
	return skip, nil
}

// ! header is the header of the frame at off, and false at the end of the frames: at padding, or where less than a
// ! header is left.
func (t tag) header(off int64) ([10]byte, bool, error) {
	var h [10]byte
	if !t.resynced && off+int64(len(h)) > t.size {
		return h, false, nil
	}
	n, err := t.r.ReadAt(h[:], off)
	switch {
	case n == len(h):
		return h, h[0] != 0, nil
	case !errors.Is(err, io.EOF):
		return h, false, err
	case t.resynced:
		return h, false, nil
	}
	return h, false, damagedf("the file ends inside its ID3 tag")
}

// ! frameSize is the size in the frame header h, which is read as plain when the tag's sizes are, or when a byte
// ! has its high bit set.
func (t tag) frameSize(h [10]byte) uint32 {
	if safe, ok := syncsafe(h[4:]); ok && !t.plain {
		return safe
	}
	return binary.BigEndian.Uint32(h[4:])
}

// ! plainSizes reports whether the frame sizes of an ID3v2.4 tag, whose frames start at off, are plain, as some
// ! writers put them, rather than syncsafe. It walks the frames once each way. A walk that lands only on frame
// ! headers until padding or the end of the tag beats one that doesn't, and else the walk that reads more frames
// ! wins. A tie is syncsafe.
func (t tag) plainSizes(off int64) bool {
	safe, safeEnds := t.walk(off, false)
	plain, plainEnds := t.walk(off, true)
	if safeEnds != plainEnds {
		return plainEnds
	}
	return plain > safe
}

// ! walk counts the frame headers from off with sizes read as plain or syncsafe, and reports whether the last frame
// ! ends at padding, ten zero bytes or what is left of the tag, or at the end of the tag.
func (t tag) walk(off int64, plain bool) (int, bool) {
	frames := 0
	for off < t.size {
		var b [10]byte
		h := b[:min(10, t.size-off)]
		if n, _ := t.r.ReadAt(h, off); n < len(h) {
			return frames, false
		}
		if !slices.ContainsFunc(h, func(c byte) bool { return c != 0 }) {
			return frames, true
		}
		if len(h) < 10 || !frameID(h[:4]) {
			return frames, false
		}
		size, ok := binary.BigEndian.Uint32(h[4:]), true
		if !plain {
			size, ok = syncsafe(h[4:])
		}
		if off += 10 + int64(size); !ok || off > t.size {
			return frames, false
		}
		frames++
	}
	return frames, true
}

// ! frameID reports whether id can be the ID of a frame. A tag whose size counts more than its frames, as some
// ! writers' sizes do, is followed by audio where the next frame would be.
func frameID(id []byte) bool {
	for _, c := range id {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// ! priv is the data of the PRIV frame of size bytes at off, and whether TRAKTOR4 owns it. It reads the owner first,
// ! so the frame of another owner is neither read whole nor decompressed.
func (t tag) priv(off, size int64, flags byte, unsynced bool) ([]byte, bool, error) {
	c, compressed, err := content(io.NewSectionReader(t.r, off, size), t.version, flags, unsynced)
	if c == nil || err != nil {
		return nil, false, err
	}
	head := make([]byte, len(owner)+1)
	if _, err := io.ReadFull(c, head); err != nil {
		switch {
		case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
			return nil, false, nil
		case compressed:
			return nil, false, damagedf("a compressed frame is damaged: %v", err)
		}
		return nil, false, err
	}
	if string(head) != owner+"\x00" {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(c, maxFrame))
	if err != nil && compressed {
		return nil, true, damagedf("a compressed frame is damaged: %v", err)
	}
	return data, true, err
}

// ! content undoes the format flags of a frame: grouping, encryption, compression, unsynchronization and the
// ! data length indicator of ID3v2.4, and the decompressed size of ID3v2.3. It is nil for a frame it can't read,
// ! such as an encrypted one.
func content(b io.Reader, version, flags byte, unsynced bool) (io.Reader, bool, error) {
	var grouped, encrypted, compressed, lengthed bool
	if version == 4 {
		grouped, encrypted, compressed, lengthed = flags&0x40 != 0, flags&0x04 != 0, flags&0x08 != 0, flags&0x01 != 0
		unsynced = unsynced || flags&0x02 != 0
	} else {
		compressed, encrypted, grouped = flags&0x80 != 0, flags&0x40 != 0, flags&0x20 != 0
		lengthed = compressed
	}
	if encrypted {
		return nil, false, nil
	}
	var skip int64
	if grouped {
		skip++
	}
	if lengthed {
		skip += 4
	}
	if _, err := io.CopyN(io.Discard, b, skip); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if unsynced {
		b = &resyncer{r: bufio.NewReader(b)}
	}
	if !compressed {
		return b, false, nil
	}
	z, err := zlib.NewReader(b)
	if err != nil {
		return nil, true, damagedf("a compressed frame is damaged: %v", err)
	}
	return z, true, nil
}

func syncsafe(b []byte) (uint32, bool) {
	if (b[0]|b[1]|b[2]|b[3])&0x80 != 0 {
		return 0, false
	}
	return uint32(b[0])<<21 | uint32(b[1])<<14 | uint32(b[2])<<7 | uint32(b[3]), true
}

// ! A resyncer drops the zero byte that unsynchronization puts after every 0xFF.
type resyncer struct {
	ff bool
	r  *bufio.Reader
}

func (s *resyncer) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		c, err := s.r.ReadByte()
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if s.ff && c == 0 {
			s.ff = false
			continue
		}
		s.ff = c == 0xFF
		p[n] = c
		n++
	}
	return n, nil
}

// ! forward reads r as an io.ReaderAt whose offsets never go back. An offset past the end of r is a frame that runs
// ! past the end of the tag.
type forward struct {
	pos int64
	r   io.Reader
}

func (f *forward) ReadAt(p []byte, off int64) (int, error) {
	if off < f.pos {
		return 0, errors.Newf("trmd: read at %d after %d", off, f.pos)
	}
	n, err := io.CopyN(io.Discard, f.r, off-f.pos)
	f.pos += n
	if errors.Is(err, io.EOF) {
		return 0, damagedf("a frame runs past the end of the ID3 tag")
	}
	if err != nil {
		return 0, err
	}
	m, err := io.ReadFull(f.r, p)
	f.pos += int64(m)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	return m, err
}
