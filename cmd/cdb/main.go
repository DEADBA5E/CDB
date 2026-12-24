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
  cdb import DIR LIBRARY.cdb`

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
	if _, err := folder.Root(args[1]); err != nil {
		return err
	}
	db, err := cdb.Open(ctx, args[2])
	if err != nil {
		return err
	}
	defer db.Close()
	c, err := folder.Import(ctx, db, args[1])
	if err != nil {
		return err
	}
	var tracks, playlists int
	if err := db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM catalog_tracks WHERE catalog_uuid=?1), (SELECT count(*) FROM catalog_playlists WHERE catalog_uuid=?1)", c.Uuid).Scan(&tracks, &playlists); err != nil {
		return err
	}
	fmt.Printf("imported %d files and %d playlists from %s\n", tracks, playlists, args[1])
	return nil
}
