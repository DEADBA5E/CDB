package cdb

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

// ! UnpackWaveform is WaveformData for rows read with other queries, such as ListSelectedWaveforms.
// ! When the row records its entry size and count, the entries must fill exactly that many bytes,
// ! which catches a blob cut short at a frame boundary.
func UnpackWaveform(data, packed []byte, entryBytes, entryCount *int64) ([]byte, error) {
	if packed == nil {
		return data, nil
	}
	var width int64
	if entryBytes != nil {
		width = *entryBytes
	}
	out, err := wavepack.Unpack(packed, width)
	if err != nil {
		return nil, errors.Wrap(err, "cdb: waveform")
	}
	if entryBytes != nil && entryCount != nil && int64(len(out)) != *entryBytes**entryCount {
		return nil, errors.Wrapf(wavepack.ErrCorrupt, "cdb: waveform of %d bytes, not %d entries of %d", len(out), *entryCount, *entryBytes)
	}
	return out, nil
}

// ! minPacked is the size below which a waveform stays in data: packing saves nothing there.
const minPacked = 64

// ! PackWaveform moves a waveform's entries from data to data_packed. One already packed, with fewer
// ! than minPacked bytes, or whose entry size and count don't multiply to its length, is returned as
// ! it is: UnpackWaveform would reject that length once packed.
func PackWaveform(w Waveform) Waveform {
	if w.DataPacked != nil || len(w.Data) < minPacked {
		return w
	}
	if w.EntryBytes != nil && w.EntryCount != nil && *w.EntryBytes**w.EntryCount != int64(len(w.Data)) {
		return w
	}
	var width int64
	if w.EntryBytes != nil {
		width = *w.EntryBytes
	}
	w.DataPacked, w.Data = wavepack.Pack(w.Data, width), nil
	return w
}

// ! PackWaveforms packs every waveform row of db that PackWaveform would, batch rows per transaction, and
// ! returns how many it packed. It doesn't reclaim the space the raw rows took; VACUUM does.
func PackWaveforms(ctx context.Context, db *sql.DB, batch int) (int, error) {
	packed := 0
	for {
		n, err := packBatch(ctx, db, batch)
		packed += n
		if err != nil || n == 0 {
			return packed, err
		}
	}
}

func packBatch(ctx context.Context, db *sql.DB, batch int) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := CheckWritable(ctx, tx); err != nil {
		return 0, err
	}
	type row struct {
		data       []byte
		entryBytes *int64
		entryCount *int64
		id         int64
	}
	var rows []row
	err = queryEach(ctx, tx, "SELECT rowid, data, entry_bytes, entry_count FROM waveforms WHERE data_packed IS NULL AND length(data) >= ? AND (entry_bytes IS NULL OR entry_count IS NULL OR entry_bytes * entry_count = length(data)) LIMIT ?", func(r *sql.Rows) error {
		var w row
		if err := r.Scan(&w.id, &w.data, &w.entryBytes, &w.entryCount); err != nil {
			return err
		}
		rows = append(rows, w)
		return nil
	}, minPacked, batch)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		w := PackWaveform(Waveform{Data: r.data, EntryBytes: r.entryBytes, EntryCount: r.entryCount})
		if _, err := tx.ExecContext(ctx, "UPDATE waveforms SET data_packed = ?, data = NULL WHERE rowid = ?", w.DataPacked, r.id); err != nil {
			return 0, err
		}
	}
	return len(rows), errors.Wrap(tx.Commit(), "cdb: pack waveforms")
}
