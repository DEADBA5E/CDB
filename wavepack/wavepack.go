// ! Package wavepack packs waveform entries for the data_packed column of a CDB file: the entries
// ! transposed into one plane per byte of an entry, delta-coded byte by byte over the whole stream,
// ! in one or more zstd frames. doc/spec.md describes the format for readers in other languages.
package wavepack

import (
	"encoding/binary"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/cockroachdb/errors"
	"github.com/klauspost/compress/zstd"
)

const (
	// ! frameSize is the most stream bytes Pack puts in one frame, the size of a zstd block.
	frameSize = 128 << 10
	maxSize   = 256 << 20
	// ! parallelSize is the stream length from which Unpack decodes frames on several goroutines. A
	// ! goroutine takes tens of microseconds to start, about what 40 KiB take to decode.
	parallelSize = 48 << 10
	// ! planeSize is the plane length from which Pack starts a frame at each plane, which then gets
	// ! tables of its own; below it the extra tables cost more than they save.
	planeSize = 8 << 10
	// ! pooledSize is the largest scratch buffer kept for the next call.
	pooledSize = 16 << 20
	// ! slack is the room the zstd decoder wants past the end of its output to copy in blocks, which
	// ! makes it about a third faster.
	slack = 32
	// ! smallFrame is the stream bytes per frame below which frames only cost: a blob may have at
	// ! most one frame per smallFrame bytes, plus one per plane of at least planeSize bytes and a
	// ! few, or it is rejected.
	smallFrame = 64
)

var ErrCorrupt = errors.New("wavepack: corrupt data")

var (
	// ! Frames carry a checksum, the only integrity check a waveform has, and Unpack verifies one when
	// ! a frame has it. Single-segment frames always declare their size, which lets Unpack place the
	// ! frames before it decodes them.
	decoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(maxSize))
	encoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true))

	scratch sync.Pool
)

// ! Pack returns data packed. entryBytes is the size of an entry; below 1 counts as 1.
func Pack(data []byte, entryBytes int64) []byte {
	width := width(entryBytes, len(data))
	buf := borrow(len(data))
	defer lend(buf)
	stream := (*buf)[:len(data)]
	split(stream, data, width)

	out := make([]byte, 0, len(data)/2+64)
	runs, run := 1, len(data)
	if entries := len(data) / width; entries >= planeSize {
		runs, run = width, entries
	}
	for i := range runs {
		start, end := i*run, (i+1)*run
		if i == runs-1 {
			end = len(data)
		}
		frames := (end - start + frameSize - 1) / frameSize
		for j := range frames {
			out = encoder.EncodeAll(stream[start+(end-start)*j/frames:start+(end-start)*(j+1)/frames], out)
		}
	}
	return out
}

func Unpack(packed []byte, entryBytes int64) ([]byte, error) {
	return AppendUnpack(make([]byte, 0), packed, entryBytes)
}

// ! Size returns the number of bytes that Unpack would return for packed, as its frames declare it,
// ! without decompressing them.
func Size(packed []byte, entryBytes int64) (int, error) {
	_, size, ok := measure(packed, entryBytes)
	if !ok {
		return 0, ErrCorrupt
	}
	return size, nil
}

// ! AppendUnpack appends the entries that packed holds to dst, which it grows once by their size.
// ! On an error it returns dst as it was.
func AppendUnpack(dst, packed []byte, entryBytes int64) ([]byte, error) {
	frames, size, ok := measure(packed, entryBytes)
	if !ok {
		return dst, ErrCorrupt
	}
	buf := borrow(size + len(frames)*slack)
	defer lend(buf)
	stream, err := decode((*buf)[:size+len(frames)*slack], frames, size)
	if err != nil {
		return dst, err
	}
	dst = slices.Grow(dst, size)
	join(dst[len(dst):len(dst)+size], stream, width(entryBytes, size))
	return dst[:len(dst)+size], nil
}

type part struct {
	declared int
	packed   []byte
}

// ! decode decompresses the frames into buf, each slack bytes after the one before, since the zstd
// ! decoder may write that far past a frame's end, then closes up the gaps and returns the stream.
// ! A long stream of several frames decodes them side by side, on at most GOMAXPROCS goroutines.
func decode(buf []byte, frames []part, size int) ([]byte, error) {
	errs := make([]error, len(frames))
	offsets := make([]int, len(frames))
	at := 0
	for i, f := range frames {
		offsets[i] = at
		at += f.declared + slack
	}
	workers := 1
	if len(frames) > 1 && size >= parallelSize {
		workers = min(len(frames), runtime.GOMAXPROCS(0))
	}
	var next atomic.Int64
	work := func() {
		for {
			i := int(next.Add(1)) - 1
			if i >= len(frames) {
				return
			}
			errs[i] = decodeFrame(buf[offsets[i]:offsets[i]+frames[i].declared+slack], frames[i])
		}
	}
	var wait sync.WaitGroup
	for range workers - 1 {
		wait.Go(work)
	}
	work()
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	at = 0
	for i, f := range frames {
		copy(buf[at:], buf[offsets[i]:offsets[i]+f.declared])
		at += f.declared
	}
	return buf[:at], nil
}

func decodeFrame(into []byte, f part) error {
	got, err := decoder.DecodeAll(f.packed, into[:0:len(into)])
	if err != nil {
		return corrupt(err)
	}
	if len(got) != f.declared {
		return ErrCorrupt
	}
	if f.declared > 0 && &got[0] != &into[0] {
		copy(into, got)
	}
	return nil
}

func corrupt(err error) error {
	return errors.Wrapf(ErrCorrupt, "%v", err)
}

// ! width is the entry size, clamped to the length of the data: an entry longer than the data holds
// ! no whole entry either way, and the stream is the same.
func width(entryBytes int64, length int) int {
	return int(min(max(entryBytes, 1), int64(max(length, 1))))
}

func borrow(size int) *[]byte {
	if buf, _ := scratch.Get().(*[]byte); buf != nil && cap(*buf) >= size {
		*buf = (*buf)[:cap(*buf)]
		return buf
	}
	buf := make([]byte, size)
	return &buf
}

func lend(buf *[]byte) {
	if cap(*buf) <= pooledSize {
		scratch.Put(buf)
	}
}

// ! measure cuts packed into its frames and adds up the sizes they declare. ok is false when packed
// ! isn't a run of whole zstd frames that each declare a size, when they declare more than maxSize,
// ! or when there are more frames than the size allows.
func measure(packed []byte, entryBytes int64) (frames []part, size int, ok bool) {
	count := 0
	for rest := packed; len(rest) > 0; count++ {
		length, declared, ok := frame(rest)
		if !ok {
			return nil, 0, false
		}
		size += declared
		if size > maxSize {
			return nil, 0, false
		}
		rest = rest[length:]
	}
	if count > size/smallFrame+min(width(entryBytes, size), size/planeSize)+8 {
		return nil, 0, false
	}
	frames = make([]part, 0, count)
	for len(packed) > 0 {
		length, declared, _ := frame(packed)
		frames = append(frames, part{declared: declared, packed: packed[:length]})
		packed = packed[length:]
	}
	return frames, size, true
}

// ! frame reads the layout of the zstd frame that b starts with (RFC 8878, section 3.1.1): its
// ! length in b and the content size its header declares. ok is false for a frame without one,
// ! one that runs past b, and anything else.
func frame(b []byte) (length, size int, ok bool) {
	if len(b) < 6 || binary.LittleEndian.Uint32(b) != 0xFD2FB528 {
		return 0, 0, false
	}
	descriptor := b[4]
	single := descriptor&0x20 != 0
	at := 5
	if !single {
		at++
	}
	at += [4]int{0, 1, 2, 4}[descriptor&3]
	field := int(descriptor >> 6)
	if field == 0 && !single {
		return 0, 0, false
	}
	bytes := [4]int{1, 2, 4, 8}[field]
	if len(b) < at+bytes {
		return 0, 0, false
	}
	var declared uint64
	switch field {
	case 0:
		declared = uint64(b[at])
	case 1:
		declared = uint64(binary.LittleEndian.Uint16(b[at:])) + 256
	case 2:
		declared = uint64(binary.LittleEndian.Uint32(b[at:]))
	default:
		declared = binary.LittleEndian.Uint64(b[at:])
	}
	at += bytes
	if declared > maxSize {
		return 0, 0, false
	}
	for last := false; !last; {
		if len(b) < at+3 {
			return 0, 0, false
		}
		header := int(b[at]) | int(b[at+1])<<8 | int(b[at+2])<<16
		at += 3
		switch header >> 1 & 3 {
		case 1:
			at++
		case 3:
			return 0, 0, false
		default:
			at += header >> 3
		}
		last = header&1 != 0
	}
	if descriptor&4 != 0 {
		at += 4
	}
	if len(b) < at {
		return 0, 0, false
	}
	return at, int(declared), true
}

// ! split writes the stream of data: byte j of every whole entry, for j from 0 to width-1, then the
// ! bytes past the last whole entry, each byte as its difference from the one before it.
func split(stream, data []byte, width int) {
	entries := len(data) / width
	var previous byte
	at := 0
	for j := range width {
		for i := range entries {
			b := data[i*width+j]
			stream[at], previous = b-previous, b
			at++
		}
	}
	for _, b := range data[at:] {
		stream[at], previous = b-previous, b
		at++
	}
}

// ! join writes to out the entries of stream, the inverse of split; out is as long as stream. A
// ! plane starts from the last byte of the plane before it, which is the sum of the stream up to
// ! there, so the planes are summed first and then run together in one pass over out.
func join(out, stream []byte, width int) {
	entries := len(out) / width
	if width == 1 {
		entries = 0
	}
	plane := func(j int) []byte { return stream[j*entries : (j+1)*entries] }
	var previous byte
	switch width {
	case 1:
	case 2:
		previous = join2(out[:2*entries], plane(0), plane(1))
	case 3:
		previous = join3(out[:3*entries], plane(0), plane(1), plane(2))
	default:
		starts := make([]byte, width)
		for j := 1; j < width; j++ {
			starts[j] = starts[j-1] + sum(plane(j-1))
		}
		for i := range entries {
			for j := range width {
				starts[j] += stream[j*entries+i]
				out[i*width+j] = starts[j]
			}
		}
		previous = starts[width-1]
	}
	rest := out[entries*width:]
	for i, d := range stream[entries*width:] {
		previous += d
		rest[i] = previous
	}
}

func join2(out, p0, p1 []byte) byte {
	p1 = p1[:len(p0)]
	var a byte
	b := sum(p0)
	for i := range p0 {
		a += p0[i]
		b += p1[i]
		out[2*i] = a
		out[2*i+1] = b
	}
	return b
}

func join3(out, p0, p1, p2 []byte) byte {
	p1, p2 = p1[:len(p0)], p2[:len(p0)]
	var a byte
	b := sum(p0)
	c := b + sum(p1)
	for i := range p0 {
		a += p0[i]
		b += p1[i]
		c += p2[i]
		out[3*i] = a
		out[3*i+1] = b
		out[3*i+2] = c
	}
	return c
}

// ! sum adds up the bytes of b, 32 at a time: the byte pairs of each word in four 16-bit lanes,
// ! which hold 64 words before one can overflow.
func sum(b []byte) byte {
	const low = 0x00FF00FF00FF00FF
	pairs := func(b []byte) uint64 {
		x := binary.LittleEndian.Uint64(b)
		return x&low + x>>8&low
	}
	var total uint64
	for len(b) >= 32 {
		var lanes0, lanes1 uint64
		chunk := b[:min(len(b)/32, 32)*32]
		b = b[len(chunk):]
		for ; len(chunk) >= 32; chunk = chunk[32:] {
			lanes0 += pairs(chunk) + pairs(chunk[8:])
			lanes1 += pairs(chunk[16:]) + pairs(chunk[24:])
		}
		for _, lanes := range [2]uint64{lanes0, lanes1} {
			total += lanes&0xFFFF + lanes>>16&0xFFFF + lanes>>32&0xFFFF + lanes>>48
		}
	}
	for _, x := range b {
		total += uint64(x)
	}
	return byte(total)
}
