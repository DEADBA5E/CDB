package v2_test

import (
	"testing"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

func TestRules(t *testing.T) {
	t.Run("stars", func(t *testing.T) {
		require.Zero(t, cdb.Stars(nil))
		for _, tc := range []struct {
			name         string
			rating, want int64
		}{
			{name: "beyond five", rating: 1000, want: 5},
			{name: "five", rating: 100, want: 5},
			{name: "four of an older library", rating: 4, want: 4},
			{name: "half", rating: 10, want: 1},
			{name: "negative", rating: -20},
			{name: "one", rating: 20, want: 1},
			{name: "three and a half", rating: 70, want: 4},
			{name: "unrated"},
		} {
			t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, cdb.Stars(&tc.rating)) })
		}
	})

	t.Run("tempo and key", func(t *testing.T) {
		tag := cdb.Track{Bpm100: new(int64(12000)), Key: new("8A")}
		for _, tc := range []struct {
			analysis cdb.Analysis
			bpm      int64
			key      string
			name     string
		}{
			{analysis: cdb.Analysis{Bpm100: new(int64(12800)), Key: new("9A")}, bpm: 12800, key: "9A", name: "analysis"},
			{analysis: cdb.Analysis{Bpm100: new(int64(12800))}, bpm: 12800, key: "8A", name: "analysis without a key"},
			{analysis: cdb.Analysis{Bpm100: new(int64(0)), Key: new("")}, bpm: 12000, key: "8A", name: "empty analysis"},
			{bpm: 12000, key: "8A", name: "no analysis"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := tag.Analyzed(tc.analysis)
				require.Equal(t, tc.bpm, *got.Bpm100)
				require.Equal(t, tc.key, *got.Key)
				require.Equal(t, int64(12000), *tag.Bpm100)
			})
		}
	})
	t.Run("hot cues", func(t *testing.T) {
		for slot := range int64(9) {
			require.Equal(t, slot, cdb.HotCueSlot(cdb.HotCueNumber(slot)))
		}
		require.Equal(t, []int64{3, 5, 9}, []int64{cdb.HotCueNumber(3), cdb.HotCueNumber(4), cdb.HotCueNumber(8)})
		require.Equal(t, []int64{4, 0, 0}, []int64{cdb.HotCueSlot(4), cdb.HotCueSlot(10), cdb.HotCueSlot(-1)})
	})
	t.Run("hot cue colors", func(t *testing.T) {
		require.Equal(t, int64(42), cdb.Cue{ColorCode: new(int64(42)), ColorID: new(int64(3))}.HotCueColor())
		require.Equal(t, int64(3), cdb.Cue{ColorID: new(int64(3))}.HotCueColor())
		require.Zero(t, cdb.Cue{}.HotCueColor())
		red, ok := cdb.CueColor(42)
		require.True(t, ok)
		require.Equal(t, [3]byte{0xff, 0, 0}, red)
		for _, code := range []int64{0, 65} {
			_, ok := cdb.CueColor(code)
			require.False(t, ok)
		}
	})
}
