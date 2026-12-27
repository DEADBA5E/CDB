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
	"github.com/DEADBA5E/CDB/traktor"
	"github.com/cockroachdb/errors"
)

type tool struct{ err, out io.Writer }

func New(stdout, stderr io.Writer) cli.Tool {
	t := tool{err: stderr, out: stdout}
	return cli.Tool{
		About:    "cdb keeps a library of DJ tracks and playlists in a .cdb file.",
		Commands: []cli.Command{t.importer(), t.migrate(), t.pack()},
		Name:     "cdb",
		Notes:    "SRC is a music folder, an audio file, a .cdb library or sidecar, an iTunes XML export, or a\nTraktor collection .nml (default: the current folder).",
		Usage:    "[SRC]",
	}
}

func (t tool) importer() cli.Command {
	fl := cli.NewFlags("import")
	analyze := fl.Bool("analyze", false, "then add the waveforms and analyses the library lacks, with deadbea7")
	var maps mapFlags
	fl.Var(&maps, "map", "OLD=NEW|find a .nml's files below OLD in NEW instead; the first -map that matches\nwins. An OLD that starts with / matches any volume, else it starts with\nthe volume's name, as in \"My Disk/Music\". A path no -map matches is\nlooked for as written, then below /Volumes/VOLUME")
	out := fl.String("o", "", "LIBRARY.cdb|library to import into, instead of the one SRC belongs to")
	verbose := fl.Bool("v", false, "list what an XML or .nml import skips, or imports without a file")
	return cli.Command{
		About: `Bring a library up to date with its music folder and the .m3u playlists in it, or import
an iTunes or Music.app library from its XML export, or a Traktor collection from its .nml,
into the library named by -o.

A .cdb is updated in place. A folder uses the library in it or in a folder above it that
covers it, or else gets a new main.cdb. An audio file outside a library gets a sidecar
next to it, such as track.flac.cdb. Tracks whose file is gone are kept, and so are
playlists made in the library. An XML export comes in once, into a library with no other
tracks. Its track paths are relative to its iTunes folder, so keep the library there or
next to a link to its media folder.

A .nml comes in the same way, with its track paths relative to the folder of the library.
Its paths are those of the machine that wrote it; use -map to say where the files are now.
Tracks whose file is missing or outside that folder come in without one. An import that
finds none of its files saves nothing, so it can run again with other maps.

With -analyze, the import is saved first, so the library can be used at once, and then
"deadbea7 analyze -fill" adds what is missing track by track, replacing nothing. Run the
same command again to continue an analysis that was stopped.`,
		Args:    "[SRC]",
		Flags:   fl,
		MaxArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			if *out != "" && !source.IsLibrary(*out) {
				return cli.UsageError("import: -o %s is not a .cdb", *out)
			}
			if len(args) == 1 && isNML(args[0]) {
				if *out == "" {
					return cli.UsageError("import: a .nml collection needs -o LIBRARY.cdb")
				}
				return t.traktor(ctx, args[0], *out, maps, *analyze, *verbose)
			}
			if len(maps) > 0 {
				return cli.UsageError("import: -map is only for a .nml collection")
			}
			if len(args) == 1 && isXML(args[0]) {
				if *out == "" {
					return cli.UsageError("import: an XML export needs -o LIBRARY.cdb")
				}
				return t.itunes(ctx, args[0], *out, *analyze, *verbose)
			}
			return t.sync(ctx, args, *out, *analyze)
		},
		Summary: "Bring a library up to date with its music folder, or an iTunes or Traktor library",
	}
}

// ! mapFlags gathers every -map of one run.
type mapFlags []traktor.Map

func (m *mapFlags) Reset() { *m = nil }

func (m *mapFlags) Set(s string) error {
	mp, err := traktor.ParseMap(s)
	if err != nil {
		return err
	}
	*m = append(*m, mp)
	return nil
}

func (m *mapFlags) String() string { return "" }

func (t tool) sync(ctx context.Context, args []string, out string, analyze bool) error {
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
	failed := len(changes.Skipped) > 0
	if analyze {
		err := t.analyze(ctx, library, "")
		failed = failed || errors.Is(err, cli.ErrReported)
		if err != nil && !errors.Is(err, cli.ErrReported) {
			return err
		}
	}
	if failed {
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
	err = cdb.CheckWritable(ctx, db)
	if errors.Is(err, cdb.ErrNeedsMigration) {
		err = nil
	}
	return errors.Wrapf(errors.CombineErrors(err, db.Close()), "%s", library)
}
