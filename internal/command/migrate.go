package command

import (
	"context"
	"fmt"
	"io"
	"strings"

	format "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/migrate"
	v1 "github.com/DEADBA5E/CDB/v1"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

func (t tool) migrate() cli.Command {
	fl := cli.NewFlags("migrate")
	dry := fl.Bool("n", false, "show what each FILE would get, and write nothing")
	out := fl.String("o", "", "NEW.cdb|new file for the version 2 copy of a version 1 FILE")
	return cli.Command{
		About: `Upgrade each version 2 FILE in place to the latest minor version. One that fails is left as
it was.

With -n, each FILE is migrated in a transaction that is rolled back, and what each version
adds is listed, such as +table schema_versions. The command fails if a migration fails, if
the result fails the checks made before a commit, or if a change needs a new major version.

A version 1 FILE is never changed. Name the version 2 copy to make of it with -o. The copy
leaves out the row-by-row changes of the activity history, so keep the old file if you need
them.`,
		Args:    "FILE...",
		Flags:   fl,
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			if *dry && *out != "" {
				return cli.UsageError("migrate: -n and -o don't go together")
			}
			if *dry {
				return t.dryRun(ctx, args)
			}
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

// ! dryRun reports on every FILE before it fails, so that one that fails doesn't hide the others.
func (t tool) dryRun(ctx context.Context, files []string) error {
	latest, err := v2.Minor()
	if err != nil {
		return err
	}
	failed := false
	for _, file := range files {
		var b strings.Builder
		ok, err := t.dryRunFile(ctx, &b, file, latest)
		if _, werr := io.WriteString(t.out, b.String()); werr != nil {
			return werr
		}
		if err != nil {
			return err
		}
		failed = failed || !ok
	}
	if failed {
		return cli.ErrReported
	}
	return nil
}

func (t tool) dryRunFile(ctx context.Context, b *strings.Builder, file string, latest int64) (bool, error) {
	from, err := format.FileVersion(ctx, file)
	if err != nil {
		return false, err
	}
	if from.Major == v1.Major {
		fmt.Fprintln(b, t.paint(bold, fmt.Sprintf("%s: %s, needs -o NEW.cdb to make a version 2 copy", file, from)))
		return false, nil
	}
	minor, steps, err := v2.DryMigrate(ctx, file)
	var failed *v2.MigrationError
	var uncommitted *v2.CommitError
	if err != nil && !errors.As(err, &failed) && !errors.As(err, &uncommitted) {
		return false, err
	}
	if err == nil && len(steps) == 0 && minor > latest {
		fmt.Fprintln(b, t.paint(bold, fmt.Sprintf("%s: %d.%d, newer than %d.%d, left as it is", file, v2.Major, minor, v2.Major, latest)))
		return true, nil
	}
	if err == nil && len(steps) == 0 {
		fmt.Fprintln(b, t.paint(bold, fmt.Sprintf("%s: %d.%d, up to date", file, v2.Major, minor)))
		return true, nil
	}
	fmt.Fprintln(b, t.paint(bold, fmt.Sprintf("%s: %d.%d, would migrate to %d.%d", file, v2.Major, minor, v2.Major, latest)))
	views := make([]stepView, len(steps))
	for i, step := range steps {
		views[i].minor = step.Minor
		for _, c := range step.Changes {
			views[i].labels = append(views[i].labels, label{major: c.Bump() != v2.MinorBump, text: c.String()})
		}
	}
	ok := t.writeSteps(b, views) && err == nil
	switch {
	case failed != nil:
		fmt.Fprintf(b, "  %s\n", t.paint(red, failed.Error()))
	case uncommitted != nil:
		fmt.Fprintf(b, "  %s\n", t.paint(red, uncommitted.Error()))
	}
	fmt.Fprintln(b, t.paint(dim, "nothing written"))
	return ok, nil
}

type label struct {
	major bool
	text  string
}

type stepView struct {
	labels []label
	minor  int64
}

// ! writeSteps lists what each migration adds and reports whether all of it fits a minor version.
func (t tool) writeSteps(b *strings.Builder, steps []stepView) bool {
	ok := true
	for _, step := range steps {
		tag := t.paint(cyan, fmt.Sprintf("%d.%d:", v2.Major, step.minor))
		texts := make([]string, len(step.labels))
		major := false
		for i, l := range step.labels {
			texts[i] = t.paint(green, l.text)
			if l.major {
				texts[i], major = t.paint(red, l.text), true
			}
		}
		if len(texts) == 0 {
			texts = []string{t.paint(dim, "no schema change")}
		}
		fmt.Fprintf(b, "  %s %s\n", tag, strings.Join(texts, ", "))
		if major {
			ok = false
			fmt.Fprintf(b, "  %s %s\n", tag, t.paint(red, "needs a new major version, not a minor one"))
		}
	}
	return ok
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
