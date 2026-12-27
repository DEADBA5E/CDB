package command

import (
	"context"
	"fmt"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/cli"
	"github.com/cockroachdb/errors"
)

func (t tool) migrate() cli.Command {
	fl := cli.NewFlags("migrate")
	backup := fl.Bool("backup", false, "first copy each FILE to FILE.bak, which must not exist")
	return cli.Command{
		About: `Add the migrations each .cdb FILE lacks, in place, in one transaction. Programs that change
a library do this when they open it; a program that only reads one, such as a player,
needs it done first.`,
		Args:    "FILE...",
		Flags:   fl,
		MinArgs: 1,
		Run: func(ctx context.Context, args []string) error {
			for _, file := range args {
				if err := t.migrateFile(ctx, file, *backup); err != nil {
					return errors.Wrapf(err, "%s", file)
				}
			}
			return nil
		},
		Summary: "Add the migrations a library lacks",
	}
}

func (t tool) migrateFile(ctx context.Context, file string, backup bool) error {
	if backup {
		if err := cdb.Backup(ctx, file, file+".bak"); err != nil {
			return err
		}
	}
	db, err := cdb.OpenQuickWrite(ctx, file)
	if err != nil {
		return err
	}
	level, err := cdb.Level(ctx, db)
	if err == nil {
		err = cdb.Validate(ctx, db)
	}
	if err = errors.CombineErrors(err, db.Close()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(t.out, "%s: migration %d\n", file, level)
	return err
}
