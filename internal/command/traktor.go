package command

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/traktor"
)

var traktorSkips = []struct{ many, one, reason string }{
	{many: "missing files", one: "missing file", reason: traktor.SkipMissing},
	{many: "files outside the library folder", one: "file outside the library folder", reason: traktor.SkipOutside},
	{many: "duplicates", one: "duplicate", reason: traktor.SkipDuplicate},
	{many: "entries with no file", one: "entry with no file", reason: traktor.SkipNoLocation},
}

func isNML(path string) bool { return strings.EqualFold(filepath.Ext(path), ".nml") }

func (t tool) traktor(ctx context.Context, nml, out string, maps []traktor.Map, analyze, verbose bool) error {
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	opts := traktor.Options{Maps: maps, Root: filepath.Dir(abs)}
	var skipped traktor.Skipped
	return t.importFile(ctx, nml, out, analyze, traktor.ErrImported, func(db *sql.DB) (c cdb.Catalog, err error) {
		c, skipped, err = traktor.Import(ctx, db, nml, opts)
		return c, err
	}, func() { t.traktorSkipped(skipped, verbose) })
}

func (t tool) traktorSkipped(s traktor.Skipped, list bool) {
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
	for _, r := range traktorSkips {
		var items []string
		for _, e := range s.Entries[r.reason] {
			items = append(items, describeEntry(e))
		}
		add(r.one, r.many, items)
	}
	add("smart playlist", "smart playlists", s.SmartPlaylists)
	add("playlist left with none of its tracks", "playlists left with none of their tracks", s.Playlists)
	var entries []string
	for _, e := range s.PlaylistEntries {
		entries = append(entries, fmt.Sprintf("%s: %s (%s)", e.Playlist, e.Key, e.Reason))
	}
	add("playlist entry", "playlist entries", entries)
	if len(counts) == 0 {
		return
	}
	fmt.Fprintf(t.out, "  skipped %s\n", strings.Join(counts, ", "))
	if list {
		fmt.Fprint(t.out, details.String())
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
