// ! Package cdbtest has libraries to test programs that serve or export one.
package cdbtest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/folder"
)

const (
	BPM     = 120
	Seconds = 64

	channels = 2
	depth    = 2
	rate     = 44100
)

//go:embed click
var analysis embed.FS

// ! Click is a WAV file with a kick on every beat, a click on every bar and a tone at every eighth bar, for as
// ! many seconds as asked for. The click directory holds what deadbea7 finds in it.
func Click(seconds int) []byte {
	const beat = rate * 60 / BPM
	n := seconds * rate
	var b bytes.Buffer
	size := uint32(n * channels * depth)
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+size)
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(channels), uint32(rate), uint32(rate * channels * depth), uint16(channels * depth), uint16(8 * depth)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, size)
	tone := func(i int, hz, decay float64) float64 {
		t := float64(i) / rate
		return math.Sin(2*math.Pi*hz*t) * math.Exp(-decay*t)
	}
	out := make([]byte, 0, size)
	for i := range n {
		v := .5 * tone(i%beat, 55, 12)
		if at := i % (4 * beat); at < beat {
			v += .2 * tone(at, 1500, 60)
		}
		if at := i % (32 * beat); at < beat {
			v += .2 * tone(at, 880, 6)
		}
		s := uint16(int16(v * math.MaxInt16))
		for range channels {
			out = binary.LittleEndian.AppendUint16(out, s)
		}
	}
	b.Write(out)
	return b.Bytes()
}

// ! Library makes a folder of tracks into an analyzed library in the folder's main.cdb. Hot cues are at bars 1, 9,
// ! 17 and 25, and memory cues at bars 5 and 13.
func Library(ctx context.Context, dir string) (*sql.DB, error) {
	db, err := cdb.Open(ctx, filepath.Join(dir, "main.cdb"))
	if err != nil {
		return nil, err
	}
	if err := Sync(ctx, db, dir); err != nil {
		return nil, errors.CombineErrors(err, db.Close())
	}
	return db, nil
}

// ! Sync brings such a library up to date with its folder.
func Sync(ctx context.Context, db *sql.DB, dir string) error {
	if _, err := folder.Sync(ctx, db, dir); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT uuid FROM tracks WHERE uuid NOT IN (SELECT track_uuid FROM analyses)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lib cdb.Library
	for rows.Next() {
		var track string
		if err := rows.Scan(&track); err != nil {
			return err
		}
		if err := analyze(&lib, track); err != nil {
			return err
		}
	}
	if err := errors.CombineErrors(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE tracks SET bpm_100 = ?, "key" = '8A', duration = coalesce(duration, ?)`, BPM*100, Seconds)
	return err
}

func analyze(lib *cdb.Library, track string) error {
	const bar = 4 * 60_000 / BPM
	a := cdb.Analysis{Provider: new("go"), Selected: 1, TrackUuid: track, Uuid: cdb.NewUUID()}
	lib.Analyses = append(lib.Analyses, a)
	for _, ext := range anlz.Exts {
		b, err := analysis.ReadFile("click/ANLZ0000." + ext)
		if err != nil {
			return errors.Wrap(err, "cdbtest")
		}
		lib.AnalysisFiles = append(lib.AnalysisFiles, cdb.AnalysisFile{AnalysisUuid: a.Uuid, Data: b, Kind: ext, Sha256: sum(b)})
	}
	for i, c := range []struct{ bar, hot int64 }{{bar: 0, hot: 1}, {bar: 8, hot: 2}, {bar: 16, hot: 3}, {bar: 24, hot: 5}, {bar: 4}, {bar: 12}} {
		cue := cdb.Cue{AnalysisUuid: a.Uuid, CueIndex: int64(i), Kind: new("memory_cue"), TimeMs: new(c.bar * bar)}
		if c.hot > 0 {
			cue.HotCue, cue.Kind = &c.hot, new("hot_cue")
		}
		lib.Cues = append(lib.Cues, cue)
	}
	cover, err := picture()
	if err != nil {
		return err
	}
	lib.ArtworkFiles = append(lib.ArtworkFiles, cdb.ArtworkFile{Data: cover, Kind: new("artwork"), Mime: new("image/jpeg"), Sha256: sum(cover), TrackUuid: track})
	return nil
}

func sum(b []byte) *string {
	s := sha256.Sum256(b)
	return new(hex.EncodeToString(s[:]))
}

func picture() ([]byte, error) {
	const side = 240
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.Set(x, y, color.RGBA{A: 255, B: 40, G: uint8(y), R: uint8(x)})
		}
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, nil)
	return b.Bytes(), errors.Wrap(err, "cdbtest")
}

// ! Tracks saves click tracks of a second each under these names.
func Tracks(dir string, names ...string) error {
	for i, n := range names {
		file := filepath.Join(dir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return errors.Wrap(err, "cdbtest")
		}
		if err := os.WriteFile(file, append(Click(1), byte(i)), 0o644); err != nil {
			return errors.Wrap(err, "cdbtest")
		}
	}
	return nil
}
