package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"
)

func tool(got *[]string) Tool {
	play := NewFlags("play")
	loud := play.Bool("loud", false, "play loudly")
	play.String("name", "deck", "NAME|name to show,\nin one line")
	return Tool{
		About: "tool plays.",
		Commands: []Command{
			{About: "Play SRC.", Args: "SRC [SRC]", Flags: play, MaxArgs: 2, MinArgs: 1, Run: func(_ context.Context, args []string) error {
				*got = args
				if *loud {
					*got = append(*got, "loudly")
				}
				return nil
			}, Summary: "Play"},
			{About: "Stop.", Flags: NewFlags("stop"), Run: func(context.Context, []string) error { return errors.New("stuck") }, Summary: "Stop"},
			{About: "Fail.", Flags: NewFlags("fail"), Run: func(context.Context, []string) error { return ErrReported }, Summary: "Fail"},
		},
		Name:  "tool",
		Usage: "[SRC...]",
	}
}

func TestTool(t *testing.T) {
	t.Run("runs", func(t *testing.T) {
		for _, tc := range []struct {
			args   []string
			code   int
			name   string
			stderr string
			want   string
		}{
			{args: []string{"play", "a", "-loud", "b"}, name: "flags after arguments", want: "a b loudly"},
			{args: []string{"play", "--", "-a", "-loud"}, name: "terminator", want: "-a -loud"},
			{args: []string{"play", "a", "--", "-b"}, name: "terminator after an argument", want: "a -b"},
			{args: []string{"stop"}, code: exitFailed, name: "failure", stderr: "tool: stuck\n"},
			{args: []string{"fail"}, code: exitFailed, name: "reported failure"},
			{code: exitUsage, name: "no command", stderr: `Run "tool -h"`},
			{args: []string{"eject"}, code: exitUsage, name: "unknown command", stderr: `unknown command "eject"`},
			{args: []string{"play"}, code: exitUsage, name: "too few", stderr: "want SRC [SRC]"},
			{args: []string{"play", "a", "b", "c"}, code: exitUsage, name: "too many", stderr: "want SRC [SRC]"},
			{args: []string{"stop", "a"}, code: exitUsage, name: "no arguments taken", stderr: `unexpected argument "a"`},
			{args: []string{"play", "-soft"}, code: exitUsage, name: "unknown flag", stderr: "-soft"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var got []string
				var stdout, stderr bytes.Buffer
				require.Equal(t, tc.code, tool(&got).Run(t.Context(), tc.args, &stdout, &stderr))
				require.Equal(t, tc.want, strings.Join(got, " "))
				require.Contains(t, stderr.String(), tc.stderr)
				require.Equal(t, tc.stderr == "", stderr.Len() == 0)
				require.Empty(t, stdout.String())
			})
		}
	})

	t.Run("flags start from the defaults on each run", func(t *testing.T) {
		var got []string
		var stdout, stderr bytes.Buffer
		tl := tool(&got)
		require.Zero(t, tl.Run(t.Context(), []string{"play", "-loud", "a"}, &stdout, &stderr))
		require.Equal(t, []string{"a", "loudly"}, got)
		require.Zero(t, tl.Run(t.Context(), []string{"play", "b"}, &stdout, &stderr))
		require.Equal(t, []string{"b"}, got)
	})

	t.Run("help", func(t *testing.T) {
		for _, args := range [][]string{{"-h"}, {"--help"}, {"help"}, {"play", "-h"}, {"play", "a", "-help"}} {
			var got []string
			var stdout, stderr bytes.Buffer
			tl := tool(&got)
			require.Zero(t, tl.Run(t.Context(), args, &stdout, &stderr))
			require.Empty(t, stderr.String())
			require.Contains(t, tl.Help(), "-h\n"+stdout.String())
		}
	})
}
