package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/cockroachdb/errors"
)

const usage = `usage:
  cdb import FOLDER|FILE LIBRARY.cdb`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cdb:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 3 || args[0] != "import" {
		return errors.New(usage)
	}
	st, err := os.Stat(args[1])
	if err != nil {
		return err
	}
	if !st.IsDir() && !folder.IsAudio(args[1]) {
		return errors.Newf("%s is neither a folder nor an audio file", args[1])
	}
	db, err := cdb.Open(ctx, args[2])
	if err != nil {
		return err
	}
	defer db.Close()
	c, err := folder.Sync(ctx, db, args[1])
	if err != nil {
		return err
	}
	for _, err := range c.Skipped {
		fmt.Fprintln(os.Stderr, "cdb: skipped:", err)
	}
	fmt.Printf("%d files added, %d changed, %d moved, %d missing, %d unchanged; %d playlists updated\n", c.Added, c.Changed, c.Moved, c.Missing, c.Unchanged, c.Playlists)
	return nil
}
