package v2

import (
	"context"
	"database/sql"

	"github.com/DEADBA5E/CDB/wavepack"
	"github.com/cockroachdb/errors"
)

// ! WaveformData returns a waveform's entries, whether the row holds them in data or packed in
// ! data_packed.
func WaveformData(w Waveform) ([]byte, error) {
	return UnpackWaveform(w.Data, w.DataPacked, w.EntryBytes, w.EntryCount)
}

// ! UnpackWaveform is WaveformData for rows read with other queries, such as ListSelectedWaveforms. data
// ! wins when it isn't null: a program that doesn't know data_packed may have written it since. When the
// ! row records its entry size and count, packed entries must fill exactly that many entries of
// ! entryWidth bytes, which catches a blob cut short at a frame boundary. The size the frames declare
// ! is checked before they are decompressed, so a mismatch costs no memory.
func UnpackWaveform(data, packed []byte, entryBytes, entryCount *int64) ([]byte, error) {
	if data != nil || packed == nil {
		return data, nil
	}
	width := entryWidth(entryBytes)
	if entryBytes != nil && entryCount != nil {
		size, err := wavepack.Size(packed, width)
		if err != nil {
			return nil, errors.Wrap(err, "cdb: waveform")
		}
		if int64(size) != width**entryCount {
			return nil, errors.Wrapf(wavepack.ErrCorrupt, "cdb: waveform of %d bytes, not %d entries of %d", size, *entryCount, width)
		}
	}
	out, err := wavepack.Unpack(packed, width)
	return out, errors.Wrap(err, "cdb: waveform")
}

// ! entryWidth is the size of an entry, as the spec reads entry_bytes: 1 when it is null or below 1.
func entryWidth(entryBytes *int64) int64 {
	if entryBytes == nil || *entryBytes < 1 {
		return 1
	}
	return *entryBytes
}

// ! minPacked is the size below which a waveform stays in data: packing saves nothing there.
const minPacked = 64

// ! PackWaveform moves a waveform's entries from data to data_packed, replacing what data_packed held. One
// ! with fewer than minPacked bytes in data, or whose entry size and count don't multiply to its length,
// ! is returned as it is: UnpackWaveform would reject that length once packed.
func PackWaveform(w Waveform) Waveform {
	if len(w.Data) < minPacked {
		return w
	}
	width := entryWidth(w.EntryBytes)
	if w.EntryBytes != nil && w.EntryCount != nil && width**w.EntryCount != int64(len(w.Data)) {
		return w
	}
	w.DataPacked, w.Data = wavepack.Pack(w.Data, width), nil
	return w
}

// ! PackWaveforms packs every waveform row of db that PackWaveform would, batch rows per transaction, and
// ! returns how many it packed. batch must be at least 1. It doesn't reclaim the space the raw rows took; VACUUM does.
func PackWaveforms(ctx context.Context, db *sql.DB, batch int) (int, error) {
	if batch < 1 {
		return 0, errors.Newf("cdb: pack waveforms: batch of %d rows", batch)
	}
	packed, after := 0, int64(0)
	for {
		n, last, err := packBatch(ctx, db, batch, after)
		packed += n
		if err != nil || last == after {
			return packed, err
		}
		after = last
	}
}

// ! packBatch packs up to batch rows past the rowid after, and returns how many it packed and the last
// ! rowid it read. A row that PackWaveform leaves raw is left as it is, such as one whose data is text
// ! that SQL counts in characters and Go in bytes.
func packBatch(ctx context.Context, db *sql.DB, batch int, after int64) (packed int, last int64, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, after, err
	}
	defer tx.Rollback()
	if err := CheckWritable(ctx, tx); err != nil {
		return 0, after, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT rowid, data, entry_bytes, entry_count FROM waveforms WHERE rowid > ? AND length(data) >= ? AND (entry_bytes IS NULL OR entry_count IS NULL OR max(entry_bytes, 1) * entry_count = length(data)) ORDER BY rowid LIMIT ?", after, minPacked, batch)
	if err != nil {
		return 0, after, err
	}
	last = after
	var ids []int64
	var waves []Waveform
	for rows.Next() {
		var w Waveform
		if err := rows.Scan(&last, &w.Data, &w.EntryBytes, &w.EntryCount); err != nil {
			return 0, after, errors.CombineErrors(err, rows.Close())
		}
		ids, waves = append(ids, last), append(waves, w)
	}
	if err := errors.CombineErrors(rows.Err(), rows.Close()); err != nil {
		return 0, after, err
	}
	for i, w := range waves {
		if w = PackWaveform(w); w.Data != nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE waveforms SET data_packed = ?, data = NULL WHERE rowid = ?", w.DataPacked, ids[i]); err != nil {
			return 0, after, err
		}
		packed++
	}
	return packed, last, errors.Wrap(tx.Commit(), "cdb: pack waveforms")
}
