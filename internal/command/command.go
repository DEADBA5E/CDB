package command

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/DEADBA5E/CDB/source"
	"github.com/cockroachdb/errors"
)

type tool struct{ err, out io.Writer }

func New(stdout, stderr io.Writer) cli.Tool {
	return cli.Tool{
		About:    "cdb keeps a library of DJ tracks and playlists in a .cdb file.",
		Commands: []cli.Command{tool{err: stderr, out: stdout}.importer()},
		Name:     "cdb",
		Notes:    "SRC is a music folder, an audio file or a .cdb library or sidecar (default: the current\nfolder).",
		Usage:    "[SRC]",
	}
}

func (t tool) importer() cli.Command {
	fl := cli.NewFlags("import")
	out := fl.String("o", "", "LIBRARY.cdb|library to import into, instead of the one SRC belongs to")
	return cli.Command{
		About: `Bring a library up to date with its music folder and the .m3u playlists in it.

A .cdb is updated in place. A folder uses the library in it or in a folder above it that
covers it, or else gets a new main.cdb. An audio file outside a library gets a sidecar
next to it, such as track.flac.cdb. Tracks whose file is gone are kept, and so are
playlists made in the library.`,
		Args:    "[SRC]",
		Flags:   fl,
		MaxArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			if *out != "" && !source.IsLibrary(*out) {
				return cli.UsageError("import: -o %s is not a .cdb", *out)
			}
			return t.sync(ctx, args, *out)
		},
		Summary: "Bring a library up to date with its music folder",
	}
}

func (t tool) sync(ctx context.Context, args []string, out string) error {
	library, db, changes, err := open(ctx, args, out)
	if err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	for _, err := range changes.Skipped {
		fmt.Fprintln(t.err, "cdb: skipped:", err)
	}
	fmt.Fprintf(t.out, "%s\n  %d files added, %d changed, %d moved, %d missing, %d unchanged; %d playlists updated\n", library, changes.Added, changes.Changed, changes.Moved, changes.Missing, changes.Unchanged, changes.Playlists)
	if len(changes.Skipped) > 0 {
		return cli.ErrReported
	}
	return nil
}

func open(ctx context.Context, args []string, out string) (string, *sql.DB, folder.Changes, error) {
	if out == "" {
		sources, err := source.Resolve(ctx, args)
		if err != nil {
			return "", nil, folder.Changes{}, err
		}
		if sources[0].Music == "" {
			if err := checkWritable(ctx, sources[0].Library); err != nil {
				return "", nil, folder.Changes{}, err
			}
			return "", nil, folder.Changes{}, errors.Newf("%s has no music to import; use -o to import a folder into it", sources[0].Library)
		}
		db, changes, err := sources[0].Sync(ctx)
		return sources[0].Library, db, changes, err
	}
	music := source.OrCurrent(args)[0]
	st, err := os.Stat(music)
	if err != nil {
		return "", nil, folder.Changes{}, err
	}
	if !st.IsDir() && !folder.IsAudio(music) {
		return "", nil, folder.Changes{}, errors.Newf("%s is neither a folder nor an audio file", music)
	}
	db, changes, err := source.Source{Library: out, Music: music}.Sync(ctx)
	return out, db, changes, err
}

func checkWritable(ctx context.Context, library string) error {
	db, err := cdb.OpenQuick(ctx, library)
	if err != nil {
		return err
	}
	return errors.Wrapf(errors.CombineErrors(cdb.CheckWritable(ctx, db), db.Close()), "%s", library)
}
