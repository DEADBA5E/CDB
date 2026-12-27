package command

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/DEADBA5E/CDB/traktor"
	cdb "github.com/DEADBA5E/CDB/v2"
)

var traktorSkips = []struct{ many, one, reason string }{
	{many: "duplicates", one: "duplicate", reason: traktor.SkipDuplicate},
	{many: "tracks with no file", one: "track with no file", reason: traktor.SkipNoLocation},
}

var traktorNoFile = []struct{ many, one, reason string }{
	{many: "missing files", one: "missing file", reason: traktor.FileMissing},
	{many: "files outside the library folder", one: "file outside the library folder", reason: traktor.FileOutside},
}

func isNML(path string) bool { return strings.EqualFold(filepath.Ext(path), ".nml") }

func (t tool) traktor(ctx context.Context, nml, out string, maps []traktor.Map, analyze, verbose bool) error {
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	opts := traktor.Options{Maps: maps, Root: filepath.Dir(abs)}
	var skipped traktor.Skipped
	return t.importFile(ctx, nml, out, analyze, traktor.ErrImported, "keep the library in the folder the collection was imported into", func(db *sql.DB) (c cdb.Catalog, err error) {
		c, skipped, err = traktor.Import(ctx, db, nml, opts)
		return c, err
	}, func() { t.traktorSkipped(skipped, verbose) })
}

// ! tally counts items by kind for a one-line summary, and lists them for -v.
type tally struct {
	counts  []string
	details strings.Builder
}

func (t *tally) add(one, many string, items []string) {
	if len(items) == 0 {
		return
	}
	noun := many
	if len(items) == 1 {
		noun = one
	}
	t.counts = append(t.counts, fmt.Sprintf("%d %s", len(items), noun))
	fmt.Fprintf(&t.details, "  %s:\n    %s\n", many, strings.Join(items, "\n    "))
}

func (t *tally) entries(kinds []struct{ many, one, reason string }, byReason map[string][]traktor.SkippedEntry) {
	for _, k := range kinds {
		var items []string
		for _, e := range byReason[k.reason] {
			items = append(items, describeEntry(e))
		}
		t.add(k.one, k.many, items)
	}
}

func (t tool) traktorSkipped(s traktor.Skipped, list bool) {
	var noFile, skipped tally
	noFile.entries(traktorNoFile, s.NoFile)
	skipped.entries(traktorSkips, s.Entries)
	skipped.add("smart playlist", "smart playlists", s.SmartPlaylists)
	var entries []string
	for _, e := range s.PlaylistEntries {
		entries = append(entries, fmt.Sprintf("%s: %s (%s)", e.Playlist, e.Key, e.Reason))
	}
	skipped.add("playlist entry", "playlist entries", entries)
	if len(noFile.counts) > 0 {
		fmt.Fprintf(t.out, "  imported without a file: %s\n", strings.Join(noFile.counts, ", "))
	}
	if len(skipped.counts) > 0 {
		fmt.Fprintf(t.out, "  skipped %s\n", strings.Join(skipped.counts, ", "))
	}
	if list {
		fmt.Fprint(t.out, noFile.details.String()+skipped.details.String())
	}
}

func describeEntry(s traktor.SkippedEntry) string {
	d := cmp.Or(s.Entry.Title, "(untitled)")
	if s.Entry.Artist != "" {
		d = s.Entry.Artist + " - " + d
	}
	if at := cmp.Or(s.File, s.Entry.Location.Key()); at != "" {
		d += " (" + at + ")"
	}
	return d
}
