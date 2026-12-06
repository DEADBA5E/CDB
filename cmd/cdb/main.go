package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/onelib"
	"github.com/cockroachdb/errors"
)

const usage = `usage:
  cdb import <device root> <library.cdb>      import a OneLibrary export (PIONEER/rekordbox/exportLibrary.db)
  cdb export <library.cdb> <device root>      write a OneLibrary export and its artwork, ANLZ and asset files
  cdb sidecar write <library.cdb> <track uuid> <sidecar.cdb>
  cdb sidecar read <library.cdb> <sidecar.cdb>
  cdb schema                                  print the CDB schema`

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "cdb:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 3 && args[0] == "import":
		db, err := cdb.Open(ctx, args[2])
		if err != nil {
			return err
		}
		defer db.Close()
		lib, err := onelib.Import(ctx, db, args[1])
		if err != nil {
			return err
		}
		fmt.Printf("imported %d tracks, %d playlists, %d assets\n", len(lib.Tracks), len(lib.Playlists), len(lib.Assets))
		return nil
	case len(args) == 3 && args[0] == "export":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		return onelib.Export(ctx, db, args[2])
	case len(args) == 5 && args[0] == "sidecar" && args[1] == "write":
		db, err := open(ctx, args[2])
		if err != nil {
			return err
		}
		defer db.Close()
		return cdb.WriteSidecar(ctx, db, args[3], args[4])
	case len(args) == 4 && args[0] == "sidecar" && args[1] == "read":
		db, err := cdb.Open(ctx, args[2])
		if err != nil {
			return err
		}
		defer db.Close()
		return cdb.ReadSidecar(ctx, db, args[3])
	case len(args) == 1 && args[0] == "schema":
		schema, err := cdb.Dump(ctx)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(schema)
		return errors.Wrap(err, "schema")
	}
	return errors.New(usage)
}

func open(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, errors.Wrap(err, "open library")
	}
	return cdb.Open(ctx, path)
}
