package wavepack

import (
	"bytes"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func TestPack(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	noise := make([]byte, 1001)
	for i := range noise {
		noise[i] = byte(random.UintN(256))
	}
	ramp := make([]byte, 6000)
	for i := range ramp {
		ramp[i] = byte(i / 3)
	}

	t.Run("round trip", func(t *testing.T) {
		tests := []struct {
			data       []byte
			entryBytes int64
			name       string
		}{
			{data: []byte{}, entryBytes: 1, name: "empty"},
			{data: []byte{7}, entryBytes: 3, name: "shorter than an entry"},
			{data: noise, entryBytes: 2, name: "partial last entry"},
			{data: noise, entryBytes: 0, name: "no entry size"},
			{data: ramp, entryBytes: 3, name: "three bytes"},
			{data: ramp, entryBytes: 6, name: "six bytes"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				packed := Pack(tc.data, tc.entryBytes)
				got, err := Unpack(packed, tc.entryBytes)
				require.NoError(t, err)
				require.Equal(t, tc.data, got)
			})
		}
	})

	t.Run("format", func(t *testing.T) {
		tests := []struct {
			data, stream []byte
			entryBytes   int64
			name         string
		}{
			{data: []byte{1, 10, 2, 20, 3, 30}, entryBytes: 2, name: "planes then delta", stream: []byte{1, 1, 1, 7, 10, 10}},
			{data: []byte{1, 10, 2, 20, 9}, entryBytes: 2, name: "partial entry last", stream: []byte{1, 1, 8, 10, 245}},
			{data: []byte{5, 3}, entryBytes: 1, name: "one byte entries", stream: []byte{5, 254}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				d, err := zstd.NewReader(nil)
				require.NoError(t, err)
				defer d.Close()
				stream, err := d.DecodeAll(Pack(tc.data, tc.entryBytes), nil)
				require.NoError(t, err)
				require.Equal(t, tc.stream, stream)
			})
		}
	})

	t.Run("smaller", func(t *testing.T) {
		tests := []struct {
			data []byte
			name string
		}{
			{data: ramp, name: "ramp"},
			{data: bytes.Repeat([]byte{1, 2, 3}, 2000), name: "repeat"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				require.Less(t, len(Pack(tc.data, 3)), len(tc.data)/4)
			})
		}
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			name   string
			packed []byte
		}{
			{name: "not zstd", packed: []byte("not zstd")},
			{name: "truncated", packed: Pack(ramp, 3)[:10]},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Unpack(tc.packed, 3)
				require.Error(t, err)
			})
		}
	})
}

// ! wave is data shaped like a waveform: each byte of an entry drifts on its own.
func wave(random *rand.Rand, size, width int) []byte {
	out := make([]byte, size)
	level := make([]byte, width)
	for i := range out {
		level[i%width] += byte(random.IntN(7) - 3)
		out[i] = level[i%width]
	}
	return out
}

func stream(data []byte, width int) []byte {
	out := make([]byte, len(data))
	split(out, data, width)
	return out
}

// ! singleFrame packs the way the first release of this package did: the whole stream in one frame.
func singleFrame(data []byte, width int) []byte {
	e, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
	if err != nil {
		panic(err)
	}
	return e.EncodeAll(stream(data, width), nil)
}

func frames(t *testing.T, packed []byte) int {
	t.Helper()
	n := 0
	for len(packed) > 0 {
		length, _, ok := frame(packed)
		require.True(t, ok)
		require.NotZero(t, packed[4]&4, "no checksum")
		n, packed = n+1, packed[length:]
	}
	return n
}

func TestFrames(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))

	t.Run("round trip", func(t *testing.T) {
		tests := []struct {
			name        string
			size, width int
		}{
			{name: "under a plane frame", size: 3*planeSize - 1, width: 3},
			{name: "a frame per plane", size: 3 * planeSize, width: 3},
			{name: "partial entry", size: 3*planeSize + 2, width: 3},
			{name: "two bytes", size: 2*planeSize + 7, width: 2},
			{name: "six bytes", size: 6*planeSize + 5, width: 6},
			{name: "parallel", size: 3 * 20_000, width: 3},
			{name: "one long plane", size: 3*frameSize + 5, width: 1},
			{name: "long planes", size: 3*frameSize + 1, width: 3},
			{name: "a megabyte", size: 1_000_001, width: 3},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				data := wave(random, tc.size, tc.width)
				got, err := Unpack(Pack(data, int64(tc.width)), int64(tc.width))
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})

	t.Run("layout", func(t *testing.T) {
		tests := []struct {
			name              string
			size, want, width int
		}{
			{name: "small planes share a frame", size: 3*planeSize - 3, want: 1, width: 3},
			{name: "a frame per plane", size: 3 * planeSize, want: 3, width: 3},
			{name: "a long plane takes two", size: 3*frameSize + 3, want: 6, width: 3},
			{name: "one plane", size: frameSize, want: 1, width: 1},
			{name: "one long plane", size: 2*frameSize + 1, want: 3, width: 1},
			{name: "empty", size: 0, want: 0, width: 3},
			{name: "overview", size: 7200, want: 1, width: 6},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.want, frames(t, Pack(wave(random, tc.size, tc.width), int64(tc.width))))
			})
		}
	})

	t.Run("single frame blobs", func(t *testing.T) {
		tests := []struct {
			name        string
			size, width int
		}{
			{name: "empty", size: 0, width: 1},
			{name: "overview", size: 7200, width: 6},
			{name: "detail", size: 3 * 4500, width: 3},
			{name: "long detail", size: 3 * 50_000, width: 3},
			{name: "two bytes", size: 2*40_000 + 1, width: 2},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				data := wave(random, tc.size, tc.width)
				got, err := Unpack(singleFrame(data, tc.width), int64(tc.width))
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})

	t.Run("other encoders", func(t *testing.T) {
		data := wave(random, 90_000, 3)
		chunks := func(size int, options ...zstd.EOption) []byte {
			e, err := zstd.NewWriter(nil, options...)
			require.NoError(t, err)
			var out []byte
			for chunk := range slices.Chunk(stream(data, 3), size) {
				out = e.EncodeAll(chunk, out)
			}
			return out
		}
		tests := []struct {
			name   string
			packed []byte
		}{
			{name: "small frames", packed: chunks(200, zstd.WithSingleSegment(true))},
			{name: "cut inside a plane", packed: chunks(7001)},
			{name: "no checksums", packed: chunks(30_000, zstd.WithEncoderCRC(false))},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := Unpack(tc.packed, 3)
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})

	t.Run("append", func(t *testing.T) {
		data := wave(random, 200_000, 3)
		packed := Pack(data, 3)
		got, err := AppendUnpack([]byte("head"), packed, 3)
		require.NoError(t, err)
		require.Equal(t, append([]byte("head"), data...), got)
		roomy := make([]byte, 0, len(data))
		got, err = AppendUnpack(roomy, packed, 3)
		require.NoError(t, err)
		require.Equal(t, data, got)
		require.Same(t, &roomy[:1][0], &got[0])
	})

	t.Run("corrupt", func(t *testing.T) {
		packed := Pack(wave(random, 120_000, 3), 3)
		lying := slices.Clone(packed)
		lying[6]++
		checksum := slices.Clone(packed)
		checksum[len(checksum)-1] ^= 0xFF
		plain, err := zstd.NewWriter(nil)
		require.NoError(t, err)
		var unsized []byte
		for chunk := range slices.Chunk(stream(wave(random, 2000, 3), 3), 200) {
			unsized = plain.EncodeAll(chunk, unsized)
		}
		_, _, ok := frame(unsized)
		require.False(t, ok, "frames declare their size")
		tests := []struct {
			name   string
			packed []byte
		}{
			{name: "truncated", packed: packed[:len(packed)-10]},
			{name: "truncated start", packed: packed[:7]},
			{name: "garbage", packed: []byte("not a zstd frame at all")},
			{name: "trailing bytes", packed: append(slices.Clone(packed), 1, 2, 3)},
			{name: "wrong size", packed: lying},
			{name: "bad checksum", packed: checksum},
			{name: "no declared size", packed: unsized},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := AppendUnpack([]byte("head"), tc.packed, 3)
				require.ErrorIs(t, err, ErrCorrupt)
				require.Equal(t, "head", string(got))
			})
		}
	})

	t.Run("hostile", func(t *testing.T) {
		tiny := Pack([]byte{1}, 1)
		tests := []struct {
			entryBytes int64
			name       string
			packed     []byte
			want       []byte
		}{
			{entryBytes: 1, name: "300,000 one-byte frames", packed: bytes.Repeat(tiny, 300_000)},
			{entryBytes: 1 << 40, name: "huge entries on 5 bytes", packed: Pack([]byte{1, 2, 3, 4, 5}, 1<<40), want: []byte{1, 2, 3, 4, 5}},
			{entryBytes: 1 << 40, name: "300,000 one-byte frames of huge entries", packed: bytes.Repeat(tiny, 300_000)},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				started := time.Now()
				got, err := Unpack(tc.packed, tc.entryBytes)
				elapsed := time.Since(started)
				runtime.ReadMemStats(&after)
				if tc.want == nil {
					require.ErrorIs(t, err, ErrCorrupt)
				} else {
					require.NoError(t, err)
					require.Equal(t, tc.want, got)
				}
				require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
				require.Less(t, elapsed, time.Second)
			})
		}
	})

	t.Run("sum", func(t *testing.T) {
		tests := []struct {
			name string
			size int
		}{
			{name: "empty", size: 0},
			{name: "under a word", size: 7},
			{name: "under a chunk", size: 31},
			{name: "lanes full", size: 1024},
			{name: "past lanes", size: 1025},
			{name: "large", size: 100_000},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				b := bytes.Repeat([]byte{255}, tc.size)
				for i := range b[:tc.size/2] {
					b[i] = byte(random.UintN(256))
				}
				var want byte
				for _, x := range b {
					want += x
				}
				require.Equal(t, want, sum(b))
			})
		}
	})
}

func BenchmarkUnpack(b *testing.B) {
	data := wave(rand.New(rand.NewPCG(1, 2)), 3*38_000, 3)
	packed := Pack(data, 3)
	var buf []byte
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		var err error
		if buf, err = AppendUnpack(buf[:0], packed, 3); err != nil {
			b.Fatal(err)
		}
	}
}
