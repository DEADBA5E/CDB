package xmlclean_test

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/DEADBA5E/CDB/internal/xmlclean"
	"github.com/stretchr/testify/require"
)

func TestReader(t *testing.T) {
	t.Run("replaces", func(t *testing.T) {
		for _, tc := range []struct {
			in       string
			name     string
			out      string
			replaced int
		}{
			{in: `<a b="c"/>`, name: "clean", out: `<a b="c"/>`},
			{in: "a\x01b", name: "control character", out: "a\uFFFDb", replaced: 1},
			{in: "a\xffb", name: "invalid utf-8", out: "a\uFFFDb", replaced: 1},
			{in: "a&#1;b&#x0B;c", name: "references to control characters", out: "a\uFFFDb\uFFFDc", replaced: 2},
			{in: "&amp;&#65;&#9;", name: "valid references", out: "&amp;&#65;&#9;"},
			{in: "Zo\u00eb\t\n", name: "text and whitespace", out: "Zo\u00eb\t\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := xmlclean.NewReader(strings.NewReader(tc.in))
				out, err := io.ReadAll(iotest.OneByteReader(r))
				require.NoError(t, err)
				require.Equal(t, tc.out, string(out))
				require.Equal(t, tc.replaced, r.Replaced())
			})
		}
	})
}
