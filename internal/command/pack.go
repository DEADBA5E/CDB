package command

import (
	"context"
	"fmt"
	"os"

	"github.com/DEADBA5E/CDB/cli"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

const packBatch = 500

func (t tool) pack() cli.Command {
	fl := cli.NewFlags("pack")
	vacuum := fl.Bool("vacuum", false, "then rewrite each FILE to give back the space, which needs free disk about its size")
	return cli.Command{
		About: `Pack the waveforms of each .cdb FILE that aren't packed yet, in batches of 500, each in
its own transaction. A FILE of an older version needs cdb migrate first. Packed waveforms
take about half the space, but the file only shrinks with -vacuum.`,
		Args:    "FILE...",
		Flags:   fl,
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			for _, file := range args {
				if err := t.packFile(ctx, file, *vacuum); err != nil {
					return err
				}
			}
			return nil
		},
		Summary: "Pack a library's waveforms",
	}
}

func (t tool) packFile(ctx context.Context, file string, vacuum bool) error {
	before, err := os.Stat(file)
	if err != nil {
		return err
	}
	db, err := cdb.OpenQuickWrite(ctx, file)
	if err != nil {
		return err
	}
	n, err := cdb.PackWaveforms(ctx, db, packBatch)
	if err == nil && vacuum {
		_, err = db.ExecContext(ctx, "VACUUM")
	}
	if err = errors.CombineErrors(err, db.Close()); err != nil {
		return errors.Wrapf(err, "%s", file)
	}
	after, err := os.Stat(file)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(t.out, "%s: packed %d waveforms, %d MB to %d MB\n", file, n, before.Size()>>20, after.Size()>>20)
	return err
}
