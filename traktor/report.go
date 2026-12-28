package traktor

import (
	"cmp"
	"fmt"

	"github.com/DEADBA5E/CDB/importer"
	"github.com/DEADBA5E/CDB/internal/convert"
)

type wording struct{ many, one, reason string }

var skipReasons = []wording{
	{many: "duplicates", one: "duplicate", reason: SkipDuplicate},
	{many: "tracks with no file", one: "track with no file", reason: SkipNoLocation},
}

var noFileReasons = []wording{
	{many: "missing files", one: "missing file", reason: FileMissing},
	{many: "files outside the library folder", one: "file outside the library folder", reason: FileOutside},
}

var pickWords = []wording{
	{many: "from the collection", one: "from the collection", reason: PickCollection},
	{many: "the same in the collection and the file", one: "the same in the collection and the file", reason: PickSame},
	{many: "from the files (no tempo or grid in the collection)", one: "from the file (no tempo or grid in the collection)", reason: PickFile},
	{many: "from the files (newer)", one: "from the file (newer)", reason: PickNewer},
	{many: "from the files (no grid in either, a tempo only in the file)", one: "from the file (no grid in either, a tempo only in the file)", reason: PickTempo},
}

func (s Skipped) report() importer.Report {
	var r importer.Report
	add := func(to *importer.Groups, reasons []wording, entries map[string][]SkippedEntry) {
		for _, k := range reasons {
			for _, e := range entries[k.reason] {
				to.Add(k.one, k.many, describe(e))
			}
		}
	}
	add(&r.NoFile, noFileReasons, s.NoFile)
	add(&r.Skipped, skipReasons, s.Entries)
	add(&r.Analyses, pickWords, s.Picks)
	for _, e := range s.Keys {
		r.Analyses.Add("key taken from the other", "keys taken from the other", describe(e))
	}
	r.Skipped.Add("smart playlist", "smart playlists", s.SmartPlaylists...)
	for _, e := range s.PlaylistEntries {
		r.Skipped.Add("playlist entry", "playlist entries", fmt.Sprintf("%s: %s (%s)", e.Playlist, e.Key, e.Reason))
	}
	for _, e := range s.Files {
		r.Skipped.Add("file with unreadable Traktor data", "files with unreadable Traktor data", describe(e))
	}
	for _, e := range s.Cues {
		r.Skipped.Add("cue with no position", "cues with no position", describe(SkippedEntry{Entry: e}))
	}
	return r
}

func describe(s SkippedEntry) string {
	return convert.Describe(s.Entry.Artist, s.Entry.Title, cmp.Or(s.File, s.Entry.Location.Key()))
}
