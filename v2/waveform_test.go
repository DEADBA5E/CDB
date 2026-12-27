package v2_test

import (
	"database/sql"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/DEADBA5E/CDB/wavepack"
	"github.com/stretchr/testify/require"
)

func synthetic(entries, entryBytes int) []byte {
	out := make([]byte, entries*entryBytes)
	for i := range entries {
		for j := range entryBytes {
			out[i*entryBytes+j] = byte(64 + 60*math.Sin(float64(i)/(9+float64(j))) + float64(i%3))
		}
	}
	return out
}

func waveformBytes(t *testing.T, lib cdb.Library) map[int64][]byte {
	t.Helper()
	out := map[int64][]byte{}
	for _, w := range lib.Waveforms {
		data, err := cdb.WaveformData(w)
		require.NoError(t, err)
		out[w.WaveformID] = data
	}
	return out
}

func TestWaveformPacking(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		tests := []struct {
			entries, entryBytes int
			kind                string
		}{
			{entries: 400, entryBytes: 1, kind: "PWAV"},
			{entries: 100, entryBytes: 1, kind: "PWV2"},
			{entries: 1500, entryBytes: 1, kind: "PWV3"},
			{entries: 1200, entryBytes: 6, kind: "PWV4"},
			{entries: 1500, entryBytes: 2, kind: "PWV5"},
			{entries: 1200, entryBytes: 3, kind: "PWV6"},
			{entries: 1500, entryBytes: 3, kind: "PWV7"},
		}
		for _, tc := range tests {
			t.Run(tc.kind, func(t *testing.T) {
				data := synthetic(tc.entries, tc.entryBytes)
				w := cdb.PackWaveform(cdb.Waveform{Data: data, EntryBytes: new(int64(tc.entryBytes)), Kind: new(tc.kind)})
				require.Nil(t, w.Data)
				got, err := cdb.WaveformData(w)
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})

	t.Run("stays raw", func(t *testing.T) {
		tests := []struct {
			data                   []byte
			entryBytes, entryCount *int64
			name                   string
		}{
			{data: []byte{}, entryBytes: new(int64(1)), name: "empty"},
			{data: make([]byte, 10), entryBytes: new(int64(1)), name: "ten bytes"},
			{data: make([]byte, 63), entryBytes: new(int64(1)), name: "under 64 bytes"},
			{data: make([]byte, 400), entryBytes: new(int64(3)), entryCount: new(int64(100)), name: "count too small"},
			{data: make([]byte, 400), entryBytes: new(int64(0)), entryCount: new(int64(100)), name: "count off with no entry size"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				w := cdb.PackWaveform(cdb.Waveform{Data: tc.data, EntryBytes: tc.entryBytes, EntryCount: tc.entryCount})
				require.Equal(t, tc.data, w.Data)
				require.Nil(t, w.DataPacked)

				db, _ := baseline(t)
				_, err := db.Exec("UPDATE waveforms SET data = ?, entry_bytes = ?, entry_count = ?", tc.data, tc.entryBytes, tc.entryCount)
				require.NoError(t, err)
				n, err := cdb.PackWaveforms(t.Context(), db, 1)
				require.NoError(t, err)
				require.Zero(t, n)
				var raw bool
				require.NoError(t, db.QueryRow("SELECT data IS NOT NULL AND length(data) = ? AND data_packed IS NULL FROM waveforms", len(tc.data)).Scan(&raw))
				require.True(t, raw)
			})
		}
	})

	t.Run("entry size below 1", func(t *testing.T) {
		tests := []struct {
			entryBytes int64
			name       string
		}{
			{entryBytes: 0, name: "zero"},
			{entryBytes: -3, name: "negative"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				data := synthetic(400, 1)
				w := cdb.PackWaveform(cdb.Waveform{Data: data, EntryBytes: new(tc.entryBytes), EntryCount: new(int64(400))})
				require.Nil(t, w.Data)
				got, err := cdb.WaveformData(w)
				require.NoError(t, err)
				require.Equal(t, data, got)
			})
		}
	})

	t.Run("text data", func(t *testing.T) {
		db, _ := baseline(t)
		text := strings.Repeat("é", 70)
		_, err := db.Exec("UPDATE waveforms SET data = ?, entry_bytes = 1, entry_count = 70", text)
		require.NoError(t, err)
		n, err := cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Zero(t, n)
		var kind, data string
		var packed sql.NullString
		require.NoError(t, db.QueryRow("SELECT typeof(data), data, data_packed FROM waveforms").Scan(&kind, &data, &packed))
		require.Equal(t, []any{"text", text, false}, []any{kind, data, packed.Valid})
	})

	t.Run("length", func(t *testing.T) {
		tests := []struct {
			entries int64
			name    string
		}{
			{entries: 1199, name: "fewer entries"},
			{entries: 1201, name: "more entries"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				w := cdb.PackWaveform(cdb.Waveform{Data: synthetic(1200, 3), EntryBytes: new(int64(3)), EntryCount: new(int64(1200))})
				require.NotNil(t, w.DataPacked)
				w.EntryCount = new(tc.entries)
				_, err := cdb.WaveformData(w)
				require.ErrorIs(t, err, wavepack.ErrCorrupt)
			})
		}
	})

	t.Run("hostile size", func(t *testing.T) {
		// ! One empty frame that declares 200 MiB.
		packed := []byte{0x28, 0xB5, 0x2F, 0xFD, 0xA0, 0, 0, 0x80, 0x0C, 1, 0, 0}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := cdb.UnpackWaveform(nil, packed, new(int64(3)), new(int64(1200)))
		runtime.ReadMemStats(&after)
		require.ErrorIs(t, err, wavepack.ErrCorrupt)
		require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
	})

	t.Run("batch below 1", func(t *testing.T) {
		for _, batch := range []int{0, -1} {
			db, _ := baseline(t)
			_, err := db.Exec("UPDATE waveforms SET data = zeroblob(400), entry_bytes = 1, entry_count = 400")
			require.NoError(t, err)
			n, err := cdb.PackWaveforms(t.Context(), db, batch)
			require.ErrorContains(t, err, "batch")
			require.Zero(t, n)
		}
	})

	t.Run("data wins", func(t *testing.T) {
		packed, written := synthetic(400, 1), synthetic(400, 1)
		written[0]++
		got, err := cdb.WaveformData(cdb.Waveform{Data: written, DataPacked: cdb.PackWaveform(cdb.Waveform{Data: packed}).DataPacked})
		require.NoError(t, err)
		require.Equal(t, written, got)

		db, _ := baseline(t)
		_, err = db.Exec("UPDATE waveforms SET data = ?, entry_bytes = 1, entry_count = 400", packed)
		require.NoError(t, err)
		n, err := cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		_, err = db.Exec("UPDATE waveforms SET data = ?", written)
		require.NoError(t, err)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Equal(t, written, waveformBytes(t, lib)[lib.Waveforms[0].WaveformID])
		n, err = cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		lib, err = cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Nil(t, lib.Waveforms[0].Data)
		require.Equal(t, written, waveformBytes(t, lib)[lib.Waveforms[0].WaveformID])
	})

	t.Run("packed file", func(t *testing.T) {
		db, path := baseline(t)
		_, err := db.Exec("UPDATE waveforms SET data = zeroblob(400), entry_bytes = 1, entry_count = 400")
		require.NoError(t, err)
		raw, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.NotEmpty(t, raw.Waveforms)
		n, err := cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Equal(t, len(raw.Waveforms), n)
		n, err = cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Zero(t, n)
		require.NoError(t, db.Close())

		ro, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		defer ro.Close()
		packed, err := cdb.Load(t.Context(), ro)
		require.NoError(t, err)
		for _, w := range packed.Waveforms {
			require.Nil(t, w.Data)
			require.NotNil(t, w.DataPacked)
		}
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, packed))
		overviews, err := cdb.New(ro).ListSelectedWaveforms(t.Context(), raw.Waveforms[0].Kind)
		require.NoError(t, err)
		require.NotEmpty(t, overviews)
		data, err := cdb.UnpackWaveform(overviews[0].Data, overviews[0].DataPacked, overviews[0].EntryBytes, overviews[0].EntryCount)
		require.NoError(t, err)
		require.Equal(t, raw.Waveforms[0].Data, data)

		copied, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "copy.cdb"))
		require.NoError(t, err)
		defer copied.Close()
		_, err = copied.Exec("DELETE FROM catalogs")
		require.NoError(t, err)
		require.NoError(t, cdb.Save(t.Context(), copied, packed))
		again, err := cdb.Load(t.Context(), copied)
		require.NoError(t, err)
		require.Equal(t, packed.Waveforms, again.Waveforms)
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, again))
	})

	t.Run("mixed file", func(t *testing.T) {
		db, _ := baseline(t)
		for i, kind := range []string{"PWV7", "PWV6", "PWV3", "PWV5"} {
			entry := int64(3)
			if kind != "PWV7" && kind != "PWV6" {
				entry = int64(1 + i%2)
			}
			data := make([]byte, 600*entry)
			for j := range data {
				data[j] = byte(j*7 + i)
			}
			_, err := db.Exec("INSERT INTO waveforms(analysis_uuid, waveform_id, kind, data, entry_bytes, entry_count, rate) VALUES (?, ?, ?, ?, ?, ?, 150)",
				"00000000-0000-7000-8000-000000001001", i+1, kind, data, entry, 600)
			require.NoError(t, err)
		}
		raw, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		_, err = cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		for _, w := range raw.Waveforms[:len(raw.Waveforms)/2] {
			_, err = db.Exec("UPDATE waveforms SET data = ?, data_packed = NULL WHERE waveform_id = ?", w.Data, w.WaveformID)
			require.NoError(t, err)
		}
		var rawRows, packedRows int
		require.NoError(t, db.QueryRow("SELECT count(data), count(data_packed) FROM waveforms").Scan(&rawRows, &packedRows))
		require.Positive(t, rawRows)
		require.Positive(t, packedRows)

		mixed, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, mixed))
		for _, kind := range []string{"PWV6", "PWV7"} {
			listed, err := cdb.New(db).ListSelectedWaveforms(t.Context(), &kind)
			require.NoError(t, err)
			for _, w := range listed {
				_, err := cdb.UnpackWaveform(w.Data, w.DataPacked, w.EntryBytes, w.EntryCount)
				require.NoError(t, err)
			}
		}

		copied, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "copy.cdb"))
		require.NoError(t, err)
		defer copied.Close()
		_, err = copied.Exec("DELETE FROM catalogs")
		require.NoError(t, err)
		require.NoError(t, cdb.Save(t.Context(), copied, mixed))
		again, err := cdb.Load(t.Context(), copied)
		require.NoError(t, err)
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, again))

		var packable int
		require.NoError(t, db.QueryRow("SELECT count(*) FROM waveforms WHERE data_packed IS NULL AND length(data) >= 64").Scan(&packable))
		n, err := cdb.PackWaveforms(t.Context(), db, 1)
		require.NoError(t, err)
		require.Equal(t, packable, n)
		packed, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, packed))
	})

	t.Run("save packs", func(t *testing.T) {
		db, _ := baseline(t)
		_, err := db.Exec("UPDATE waveforms SET data = zeroblob(400), entry_bytes = 1, entry_count = 400")
		require.NoError(t, err)
		raw, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		copied, err := cdb.Open(t.Context(), filepath.Join(t.TempDir(), "copy.cdb"))
		require.NoError(t, err)
		defer copied.Close()
		_, err = copied.Exec("DELETE FROM catalogs")
		require.NoError(t, err)
		require.NoError(t, cdb.Save(t.Context(), copied, raw))
		var unpacked int
		require.NoError(t, copied.QueryRow("SELECT count(*) FROM waveforms WHERE data IS NOT NULL OR data_packed IS NULL").Scan(&unpacked))
		require.Zero(t, unpacked)
		again, err := cdb.Load(t.Context(), copied)
		require.NoError(t, err)
		require.Equal(t, waveformBytes(t, raw), waveformBytes(t, again))
	})
}
