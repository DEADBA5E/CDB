package itunes

import (
	"cmp"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/convert"
)

var skipReasons = []struct{ many, one, reason string }{
	{many: "podcasts", one: "podcast", reason: SkipPodcast},
	{many: "videos", one: "video", reason: SkipVideo},
	{many: "audiobooks", one: "audiobook", reason: SkipAudiobook},
	{many: "iTunes U items", one: "iTunes U item", reason: SkipITunesU},
	{many: "voice memos", one: "voice memo", reason: SkipVoiceMemo},
	{many: "cloud or streaming tracks", one: "cloud or streaming track", reason: SkipRemote},
	{many: "tracks with no file", one: "track with no file", reason: SkipNoLocation},
	{many: "non-audio files", one: "non-audio file", reason: SkipNotAudio},
}

func (l Library) report() importer.Report {
	s, r := l.Skipped(), importer.Report{Damaged: l.Coerced}
	for _, k := range skipReasons {
		for _, t := range s.Tracks[k.reason] {
			r.Skipped.Add(k.one, k.many, convert.Describe(t.Artist, t.Name, cmp.Or(t.FilePath(), t.Location)))
		}
	}
	for _, p := range s.SmartPlaylists {
		r.Skipped.Add("smart playlist", "smart playlists", p.Name)
	}
	return r
}
