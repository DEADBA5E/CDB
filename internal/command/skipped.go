package command

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/DEADBA5E/CDB/itunes"
)

var skipReasons = []struct{ many, one, reason string }{
	{many: "podcasts", one: "podcast", reason: itunes.SkipPodcast},
	{many: "videos", one: "video", reason: itunes.SkipVideo},
	{many: "audiobooks", one: "audiobook", reason: itunes.SkipAudiobook},
	{many: "iTunes U items", one: "iTunes U item", reason: itunes.SkipITunesU},
	{many: "voice memos", one: "voice memo", reason: itunes.SkipVoiceMemo},
	{many: "cloud or streaming tracks", one: "cloud or streaming track", reason: itunes.SkipRemote},
	{many: "tracks with no file", one: "track with no file", reason: itunes.SkipNoLocation},
	{many: "non-audio files", one: "non-audio file", reason: itunes.SkipNotAudio},
}

func (t tool) skipped(s itunes.Skipped, list bool) {
	var counts []string
	var details strings.Builder
	add := func(one, many string, items []string) {
		if len(items) == 0 {
			return
		}
		noun := many
		if len(items) == 1 {
			noun = one
		}
		counts = append(counts, fmt.Sprintf("%d %s", len(items), noun))
		fmt.Fprintf(&details, "  %s:\n    %s\n", many, strings.Join(items, "\n    "))
	}
	for _, r := range skipReasons {
		var items []string
		for _, track := range s.Tracks[r.reason] {
			items = append(items, describe(track))
		}
		add(r.one, r.many, items)
	}
	var smart []string
	for _, p := range s.SmartPlaylists {
		smart = append(smart, p.Name)
	}
	add("smart playlist", "smart playlists", smart)
	if len(counts) == 0 {
		return
	}
	fmt.Fprintf(t.out, "  skipped %s\n", strings.Join(counts, ", "))
	if list {
		fmt.Fprint(t.out, details.String())
	}
}

func describe(t itunes.Track) string {
	s := cmp.Or(t.Name, "(untitled)")
	if t.Artist != "" {
		s = t.Artist + " - " + s
	}
	if at := cmp.Or(t.FilePath(), t.Location); at != "" {
		s += " (" + at + ")"
	}
	return s
}
