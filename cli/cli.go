package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/cockroachdb/errors"
)

const (
	exitFailed = 1
	exitUsage  = 2
)

var (
	// ! ErrReported fails a command that has already printed what went wrong.
	ErrReported = errors.New("errors were reported")
	errUsage    = errors.New("wrong usage")
)

// ! A Command's flags name their value before a | in their usage text, such as "DIR|folder to save in".
type Command struct {
	About   string
	Args    string
	Flags   *flag.FlagSet
	MaxArgs int
	MinArgs int
	Run     func(ctx context.Context, args []string) error
	Summary string
}

type Tool struct {
	About    string
	Commands []Command
	Name     string
	Notes    string
	Usage    string
}

func NewFlags(name string) *flag.FlagSet {
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	return fl
}

func UsageError(format string, args ...any) error {
	return errors.Mark(errors.Newf(format, args...), errUsage)
}

// ! Main runs a command until it is done or interrupted and returns the exit code.
func (t Tool) Main() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return t.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

func (t Tool) Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	name, err := t.run(ctx, args, stdout)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(stderr, "%s: %v\nRun \"%s -h\" for help.\n", t.Name, err, strings.TrimSpace(t.Name+" "+name))
		return exitUsage
	case !errors.Is(err, ErrReported):
		fmt.Fprintf(stderr, "%s: %v\n", t.Name, err)
	}
	return exitFailed
}

func (t Tool) run(ctx context.Context, args []string, stdout io.Writer) (name string, err error) {
	if len(args) == 0 {
		return "", UsageError("no command given")
	}
	if slices.Contains([]string{"-h", "-help", "--help", "help"}, args[0]) {
		fmt.Fprint(stdout, t.help())
		return "", nil
	}
	i := slices.IndexFunc(t.Commands, func(c Command) bool { return c.Flags.Name() == args[0] })
	if i < 0 {
		return "", UsageError("unknown command %q", args[0])
	}
	c := t.Commands[i]
	reset(c.Flags)
	rest, err := parse(c.Flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, c.help(t.Name))
		return args[0], nil
	}
	if err != nil {
		return args[0], errors.Mark(errors.Wrap(err, args[0]), errUsage)
	}
	if c.Args == "" && len(rest) > 0 {
		return args[0], UsageError("%s: unexpected argument %q", args[0], rest[0])
	}
	if len(rest) < c.MinArgs || c.MaxArgs > 0 && len(rest) > c.MaxArgs {
		return args[0], UsageError("%s: want %s", args[0], c.Args)
	}
	return args[0], c.Run(ctx, rest)
}

// ! reset sets each flag back to its default, so a Tool run more than once starts every run from the
// ! defaults. A flag whose value has a Reset method is reset with it; other values that can't be
// ! read back, such as flag.Func's, are left alone.
func reset(fl *flag.FlagSet) {
	fl.VisitAll(func(f *flag.Flag) {
		switch v := f.Value.(type) {
		case interface{ Reset() }:
			v.Reset()
		case flag.Getter:
			_ = v.Set(f.DefValue)
		}
	})
}

// ! Unlike flag.Parse, parse accepts flags after arguments, up to a "--".
func parse(fl *flag.FlagSet, args []string) (rest []string, err error) {
	for {
		if err := fl.Parse(args); err != nil {
			return nil, err
		}
		if n := len(args) - fl.NArg(); n > 0 && args[n-1] == "--" {
			return append(rest, fl.Args()...), nil
		}
		if fl.NArg() == 0 {
			return rest, nil
		}
		rest, args = append(rest, fl.Arg(0)), fl.Args()[1:]
	}
}

func (t Tool) help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nUsage: %s COMMAND [flags] %s\n\n", t.About, t.Name, t.Usage)
	var width int
	for _, c := range t.Commands {
		width = max(width, len(c.Flags.Name()))
	}
	for _, c := range t.Commands {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, c.Flags.Name(), c.Summary)
	}
	if t.Notes != "" {
		fmt.Fprintf(&b, "\n%s\n", t.Notes)
	}
	fmt.Fprintf(&b, "\nRun \"%s COMMAND -h\" for a command's flags.\nExit codes: 0 success, 1 failed, 2 wrong usage.\n", t.Name)
	return b.String()
}

func (c Command) help(tool string) string {
	var b strings.Builder
	b.WriteString("Usage: " + tool + " " + c.Flags.Name())
	var rows [][2]string
	c.Flags.VisitAll(func(f *flag.Flag) {
		value, text, ok := strings.Cut(f.Usage, "|")
		if !ok {
			value, text = "", f.Usage
		}
		if f.DefValue != "" && f.DefValue != "0" && f.DefValue != "false" {
			text += " (default " + f.DefValue + ")"
		}
		rows = append(rows, [2]string{strings.TrimSpace("-" + f.Name + " " + value), text})
	})
	if len(rows) > 0 {
		b.WriteString(" [flags]")
	}
	if c.Args != "" {
		b.WriteString(" " + c.Args)
	}
	fmt.Fprintf(&b, "\n\n%s\n", c.About)
	if len(rows) > 0 {
		b.WriteString("\n")
	}
	var width int
	for _, r := range rows {
		width = max(width, len(r[0]))
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, r[0], strings.ReplaceAll(r[1], "\n", "\n"+strings.Repeat(" ", width+4)))
	}
	return b.String()
}

// ! Help is the help of the tool and every command, for recording as its contract.
func (t Tool) Help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "$ %s -h\n%s", t.Name, t.help())
	for _, c := range t.Commands {
		fmt.Fprintf(&b, "\n$ %s %s -h\n%s", t.Name, c.Flags.Name(), c.help(t.Name))
	}
	return b.String()
}
