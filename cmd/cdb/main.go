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
  cdb import <device root> <library.cdb>      import a OneLibrary export (PIONEER/rekordbox/exportLibrary.db) as a new catalog
  cdb export <library.cdb> <device root> [catalog uuid]
                                              write a OneLibrary export of a catalog, or of the whole library
  cdb catalogs <library.cdb>                  list catalogs
  cdb dupes <library.cdb>                     list tracks that share a file hash
  cdb merge <library.cdb> <from uuid> <into uuid>
  cdb link <library.cdb> version|replaces <track uuid> <other uuid>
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
		catalog, err := onelib.Import(ctx, db, args[1])
		if err != nil {
			return err
		}
		fmt.Printf("imported catalog %s %s\n", catalog.Uuid, deref(catalog.Name))
		return nil
	case (len(args) == 3 || len(args) == 4) && args[0] == "export":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		catalog := ""
		if len(args) == 4 {
			catalog = args[3]
		}
		return onelib.Export(ctx, db, catalog, args[2])
	case len(args) == 2 && args[0] == "catalogs":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		catalogs, err := cdb.New(db).ListCatalogs(ctx)
		if err != nil {
			return errors.Wrap(err, "catalogs")
		}
		for _, c := range catalogs {
			fmt.Printf("%s\t%s\t%s\t%s\n", c.Uuid, c.Kind, deref(c.Name), deref(c.Uri))
		}
		return nil
	case len(args) == 2 && args[0] == "dupes":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		dupes, err := cdb.New(db).ListDuplicateFiles(ctx)
		if err != nil {
			return errors.Wrap(err, "dupes")
		}
		for _, d := range dupes {
			fmt.Printf("%s\t%s\n", deref(d.FileSha256), d.TrackUuids)
		}
		return nil
	case len(args) == 4 && args[0] == "merge":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		return cdb.Merge(ctx, db, args[2], args[3])
	case len(args) == 5 && args[0] == "link":
		db, err := open(ctx, args[1])
		if err != nil {
			return err
		}
		defer db.Close()
		return cdb.Link(ctx, db, args[2], args[3], args[4])
	case len(args) == 5 && args[0] == "sidecar" && args[1] == "write":
		db, err := open(ctx, args[2])
		if err != nil {
			return err
		}
		defer db.Close()
		return cdb.WriteSidecar(ctx, db, args[3], args[4])
	case len(args) == 4 && args[0] == "sidecar" && args[1] == "read":
		db, err := open(ctx, args[2])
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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
