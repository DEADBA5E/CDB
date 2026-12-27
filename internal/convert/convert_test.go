package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRating(t *testing.T) {
	t.Run("out of 100", func(t *testing.T) {
		for _, tc := range []struct {
			best   int64
			name   string
			rating int64
			want   int64
		}{
			{best: 100, name: "beyond five stars", rating: 1000, want: 100},
			{best: 100, name: "half stars", rating: 70, want: 70},
			{best: 100, name: "less than half a star", rating: 3, want: 10},
			{best: 100, name: "negative", rating: -20},
			{best: 100, name: "none"},
			{best: 5, name: "whole stars", rating: 4, want: 80},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := Rating(tc.rating, tc.best)
				if tc.want == 0 {
					require.Nil(t, got)
					return
				}
				require.Equal(t, tc.want, *got)
			})
		}
	})
}

func TestURI(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		uri := FileURI("/Music/a #1?.xml", "ID")
		require.Equal(t, "file:///Music/a%20%231%3F.xml#ID", uri)
		file, err := URIPath(uri)
		require.NoError(t, err)
		require.Equal(t, "/Music/a #1?.xml", file)
	})
}
