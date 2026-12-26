package command

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImportSkipped(t *testing.T) {
	fixture := filepath.Join("..", "..", "itunes", "testdata", "library.xml")
	const summary = "  skipped 1 podcast, 1 video, 1 audiobook, 1 iTunes U item, 2 cloud or streaming tracks, 1 non-audio file, 1 smart playlist\n"
	imported := func(t *testing.T, args ...string) string {
		t.Helper()
		code, stdout, stderr := run(t, append([]string{"import", "-o", filepath.Join(t.TempDir(), "main.cdb")}, args...)...)
		require.Zero(t, code, stderr)
		return stdout
	}

	t.Run("summary", func(t *testing.T) {
		stdout := imported(t, fixture)
		require.Contains(t, stdout, summary)
		require.NotContains(t, stdout, "Episode 1")
	})

	t.Run("verbose", func(t *testing.T) {
		stdout := imported(t, "-v", fixture)
		require.Contains(t, stdout, summary+"  podcasts:\n    Episode 1 (/Users/dj/Music/iTunes Media/Podcasts/Episode 1.mp3)\n  videos:\n")
		require.Contains(t, stdout, "  cloud or streaming tracks:\n    Store Purchase\n    Radio Stream (http://example.com/stream.mp3)\n")
		require.Contains(t, stdout, "  smart playlists:\n    Top Rated\n")
	})

	t.Run("nothing skipped", func(t *testing.T) {
		xml := filepath.Join(t.TempDir(), "empty.xml")
		require.NoError(t, os.WriteFile(xml, []byte(`<plist version="1.0"><dict><key>Tracks</key><dict/></dict></plist>`), 0o644))
		require.NotContains(t, imported(t, "-v", xml), "  skipped ")
	})
}
