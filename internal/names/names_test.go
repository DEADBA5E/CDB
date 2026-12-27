package names_test

import (
	"testing"

	"github.com/DEADBA5E/CDB/internal/names"
	"github.com/stretchr/testify/require"
)

func TestBelow(t *testing.T) {
	t.Run("paths", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			p    string
			rel  string
			root string
		}{
			{name: "below", p: "/lib/Music/a.mp3", rel: "Music/a.mp3", root: "/lib"},
			{name: "trailing slash", p: "/lib/a.mp3", rel: "a.mp3", root: "/lib/"},
			{name: "case", p: "/LIB/a.mp3", rel: "a.mp3", root: "/lib"},
			{name: "normal forms", p: "/Zoe\u0308/a.mp3", rel: "a.mp3", root: "/Zo\u00eb"},
			{name: "rest as written", p: "/lib/Zoe\u0308/A.mp3", rel: "Zoe\u0308/A.mp3", root: "/lib"},
			{name: "root itself", p: "/lib", root: "/lib"},
			{name: "outside", p: "/library/a.mp3", root: "/lib"},
			{name: "up and out", p: "/lib/../a.mp3", root: "/lib"},
			{name: "no root", p: "/a.mp3"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rel, ok := names.Below(tc.root, tc.p)
				require.Equal(t, tc.rel != "", ok)
				if ok {
					require.Equal(t, tc.rel, rel)
				}
			})
		}
	})
}

func TestKey(t *testing.T) {
	t.Run("same names", func(t *testing.T) {
		require.Equal(t, names.Key("Zo\u00eb"), names.Key("ZOE\u0308"))
		require.True(t, names.Same("Zo\u00eb", "ZOE\u0308"))
		require.False(t, names.Same("Zoe", "Zo\u00eb"))
	})
}
