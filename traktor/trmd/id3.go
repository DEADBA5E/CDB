package trmd

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"os"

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
// ! file, and is ErrNone when there is no such tag or frame. It undoes unsynchronization and compression.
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
	tag, err := io.ReadAll(io.NewSectionReader(r, 10, int64(size)))
	if err != nil {
		return nil, err
	}
	unsynced := flags&0x80 != 0
	if unsynced && version == 3 {
		tag, unsynced = resync(tag), false
	}
	if flags&0x40 != 0 {
		if len(tag) < 4 {
			return nil, damagedf("the ID3 extended header is cut short")
		}
		skip := uint64(binary.BigEndian.Uint32(tag)) + 4
		if version == 4 {
			s, ok := syncsafe(tag)
			skip = uint64(s)
			if !ok || s < 6 {
				return nil, damagedf("the ID3 extended header is damaged")
			}
		}
		if skip > uint64(len(tag)) {
			return nil, damagedf("the ID3 extended header is damaged")
		}
		tag = tag[skip:]
	}
	for len(tag) >= 10 && tag[0] != 0 {
		id := string(tag[:4])
		// ! Some writers put plain sizes in ID3v2.4 frames, so a size that isn't syncsafe is read as one.
		size := binary.BigEndian.Uint32(tag[4:])
		if s, ok := syncsafe(tag[4:]); ok && version == 4 {
			size = s
		}
		if uint64(size) > uint64(len(tag)-10) {
			return nil, damagedf("frame %q runs past the end of the ID3 tag", id)
		}
		body, fl := tag[10:10+size], tag[9]
		tag = tag[10+size:]
		if id != "PRIV" || size > maxFrame {
			continue
		}
		data, err := frameData(body, version, fl, unsynced)
		if err != nil {
			return nil, err
		}
		if o, rest, ok := bytes.Cut(data, []byte{0}); ok && string(o) == owner {
			return rest, nil
		}
	}
	return nil, ErrNone
}

// ! frameData undoes the format flags of a frame: grouping, encryption, compression, unsynchronization and the
// ! data length indicator of ID3v2.4, and the decompressed size of ID3v2.3.
func frameData(b []byte, version, flags byte, unsynced bool) ([]byte, error) {
	var grouped, encrypted, compressed, lengthed bool
	if version == 4 {
		grouped, encrypted, compressed, lengthed = flags&0x40 != 0, flags&0x04 != 0, flags&0x08 != 0, flags&0x01 != 0
		unsynced = unsynced || flags&0x02 != 0
	} else {
		compressed, encrypted, grouped = flags&0x80 != 0, flags&0x40 != 0, flags&0x20 != 0
		lengthed = compressed
	}
	if encrypted {
		return nil, nil
	}
	if grouped {
		if len(b) < 1 {
			return nil, nil
		}
		b = b[1:]
	}
	if lengthed {
		if len(b) < 4 {
			return nil, nil
		}
		b = b[4:]
	}
	if unsynced {
		b = resync(b)
	}
	if !compressed {
		return b, nil
	}
	z, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, damagedf("a compressed frame is damaged: %v", err)
	}
	out, err := io.ReadAll(io.LimitReader(z, maxFrame))
	if err != nil {
		return nil, damagedf("a compressed frame is damaged: %v", err)
	}
	return out, nil
}

func syncsafe(b []byte) (uint32, bool) {
	if (b[0]|b[1]|b[2]|b[3])&0x80 != 0 {
		return 0, false
	}
	return uint32(b[0])<<21 | uint32(b[1])<<14 | uint32(b[2])<<7 | uint32(b[3]), true
}

// ! resync drops the zero byte that unsynchronization puts after every 0xFF.
func resync(b []byte) []byte {
	if !bytes.Contains(b, []byte{0xFF, 0}) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xFF && i+1 < len(b) && b[i+1] == 0 {
			i++
		}
	}
	return out
}
