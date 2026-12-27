package command

import (
	"context"
	"fmt"

	format "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/migrate"
	v1 "github.com/DEADBA5E/CDB/v1"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

func (t tool) migrate() cli.Command {
	fl := cli.NewFlags("migrate")
	out := fl.String("o", "", "NEW.cdb|new file for the version 2 copy of a version 1 FILE")
	return cli.Command{
		About: `Upgrade each version 2 FILE in place to the latest minor version. One that fails is left as
it was. Programs built with CDB 0.6 or earlier can't open an upgraded file.

A version 1 FILE is never changed. Name the version 2 copy to make of it with -o. The copy
leaves out the row-by-row changes of the activity history, so keep the old file if you need
them.`,
		Args:    "FILE...",
		Flags:   fl,
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			if *out != "" {
				if len(args) > 1 {
					return cli.UsageError("migrate: -o takes one FILE")
				}
				return t.convert(ctx, args[0], *out)
			}
			for _, file := range args {
				if err := t.upgrade(ctx, file); err != nil {
					return err
				}
			}
			return nil
		},
		Summary: "Upgrade a library to the latest version of the format",
	}
}

func (t tool) convert(ctx context.Context, file, out string) error {
	from, err := format.FileVersion(ctx, file)
	if err != nil {
		return err
	}
	if from.Major != v1.Major {
		return errors.Newf("%s is version %s, which is upgraded in place, without -o", file, from)
	}
	if err := migrate.V1ToV2(ctx, file, out); err != nil {
		return err
	}
	return t.printVersions(ctx, out, from)
}

func (t tool) upgrade(ctx context.Context, file string) error {
	// ! A file that an interrupted write left behind has no version to read until Migrate repairs it.
	from, _ := format.FileVersion(ctx, file)
	if err := v2.Migrate(ctx, file); err != nil {
		return err
	}
	return t.printVersions(ctx, file, from)
}

func (t tool) printVersions(ctx context.Context, file string, from format.Version) error {
	to, err := format.FileVersion(ctx, file)
	if err != nil {
		return err
	}
	if from == to || from == (format.Version{}) {
		_, err = fmt.Fprintf(t.out, "%s: version %s\n", file, to)
	} else {
		_, err = fmt.Fprintf(t.out, "%s: version %s to %s\n", file, from, to)
	}
	return err
}

func (t tool) version() cli.Command {
	return cli.Command{
		About:   "Print the version of the CDB format that each FILE has, such as 2.1.",
		Args:    "FILE...",
		Flags:   cli.NewFlags("version"),
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			for _, file := range args {
				version, err := format.FileVersion(ctx, file)
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintf(t.out, "%s: %s\n", file, version); err != nil {
					return err
				}
			}
			return nil
		},
		Summary: "Print the format version of a library",
	}
}
