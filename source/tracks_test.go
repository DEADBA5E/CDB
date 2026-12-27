package source_test

import (
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"

	"github.com/DEADBA5E/CDB/source"
)

func TestTracks(t *testing.T) {
	t.Run("Asked", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			rel    string
			scopes []string
			want   bool
		}{
			{name: "everything", rel: "House/a.mp3", want: true},
			{name: "root", rel: "House/a.mp3", scopes: []string{""}, want: true},
			{name: "folder", rel: "House/a.mp3", scopes: []string{"Techno", "House"}, want: true},
			{name: "file", rel: "House/a.mp3", scopes: []string{"House/a.mp3"}, want: true},
			{name: "same start", rel: "Housework/a.mp3", scopes: []string{"House"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.Equal(t, tc.want, source.Source{Scopes: tc.scopes}.Asked(tc.rel))
			})
		}
	})
	t.Run("Audio", func(t *testing.T) {
		root, elsewhere := t.TempDir(), t.TempDir()
		inside, outside := filepath.Join(root, "a.mp3"), filepath.Join(elsewhere, "a.mp3")
		for _, file := range []string{inside, outside} {
			require.NoError(t, os.WriteFile(file, []byte("audio"), 0o644))
		}
		row := func(rel, file string) []cdb.CatalogTrack {
			return []cdb.CatalogTrack{{FilePath: &rel, FileUri: new("file://" + file)}}
		}
		for _, tc := range []struct {
			file  string
			name  string
			rel   string
			rows  []cdb.CatalogTrack
			track cdb.Track
		}{
			{file: inside, name: "library's folder first", rel: "a.mp3", rows: row("a.mp3", outside)},
			{file: outside, name: "saved address", rel: "b.mp3", rows: row("b.mp3", outside)},
			{file: inside, name: "track's own path", rel: "a.mp3", track: cdb.Track{FilePath: new("a.mp3")}},
			{file: inside, name: "path of the row that has the file", rel: "a.mp3", rows: append(row("iTunes Media/a.mp3", "/gone/a.mp3"), row("a.mp3", outside)...)},
			{name: "gone", rel: "b.mp3", rows: row("b.mp3", "/gone/b.mp3")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				file, rel, _, ok := source.Source{Root: root}.Audio(tc.track, tc.rows)
				require.Equal(t, tc.file, file)
				require.Equal(t, tc.rel, rel)
				require.Equal(t, tc.file != "", ok)
			})
		}
	})
	t.Run("Used", func(t *testing.T) {
		lists := []cdb.CatalogPlaylist{{Uuid: "folder"}, {ParentUuid: new("folder"), Uuid: "full"}, {ParentUuid: new("folder"), Uuid: "empty"}, {Uuid: "bare"}}
		var kept []string
		for _, p := range source.Used(lists, map[string]int64{"full": 2}) {
			kept = append(kept, p.Uuid)
		}
		require.Equal(t, []string{"folder", "full"}, kept)
		require.Equal(t, "bare", lists[3].Uuid)
	})
}
