package command

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/DEADBA5E/CDB/traktor/trmd"
	"github.com/DEADBA5E/CDB/traktor/trmd/trmdtest"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

func TestImportTraktor(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("..", "..", "traktor", "testdata", "collection.nml"))
	require.NoError(t, err)
	library := func(t *testing.T) (folder, lib string, maps []string) {
		t.Helper()
		folder = t.TempDir()
		for _, p := range []string{"Music/The Band/Debut/01 Opening & Closing.mp3", "Music/Zoë/AC:DC Covers/Fête.mp3"} {
			require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, p)), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(folder, p), nil, 0o644))
		}
		return folder, filepath.Join(folder, "main.cdb"), []string{"-map", "/Users/dj/Music=" + filepath.Join(folder, "Music"), "-map", "My Disk=" + filepath.Join(folder, "Disk")}
	}

	t.Run("rejects", func(t *testing.T) {
		_, lib, maps := library(t)
		for _, tc := range []struct {
			args []string
			code int
			name string
			want string
		}{
			{args: []string{"import", fixture}, code: 2, name: "no library", want: "a .nml collection needs -o LIBRARY.cdb"},
			{args: []string{"import", "-o", lib, "-map", "/a", fixture}, code: 2, name: "map without equals", want: `map "/a" is not OLD=NEW`},
			{args: []string{"import", "-o", lib, "-map", "=/b", fixture}, code: 2, name: "map without old", want: "is not OLD=NEW"},
			{args: append([]string{"import", "-o", lib, t.TempDir()}, maps...), code: 2, name: "map for a folder", want: "-map is only for a .nml collection"},
			{args: []string{"import", "-o", lib, filepath.Join(t.TempDir(), "gone.nml")}, code: 1, name: "missing collection", want: "no such file"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				code, _, stderr := run(t, tc.args...)
				require.Equal(t, tc.code, code)
				require.Contains(t, stderr, tc.want)
				require.NoFileExists(t, lib)
			})
		}
	})

	t.Run("imports", func(t *testing.T) {
		_, lib, maps := library(t)
		code, stdout, stderr := run(t, append([]string{"import", "-o", lib, fixture}, maps...)...)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, lib+"\n  5 tracks and 7 playlists imported from "+fixture+"\n")
		require.Contains(t, stdout, "  imported without a file: 2 missing files, 1 file outside the library folder\n  skipped 2 duplicates, 1 smart playlist, 1 playlist entry\n")
		require.NotContains(t, stdout, "  missing files:")
		db, err := cdb.OpenReadOnly(t.Context(), lib)
		require.NoError(t, err)
		defer db.Close()
		var paths []string
		rows, err := db.QueryContext(t.Context(), "SELECT file_path FROM tracks WHERE file_path IS NOT NULL ORDER BY file_path")
		require.NoError(t, err)
		defer rows.Close()
		for rows.Next() {
			var p string
			require.NoError(t, rows.Scan(&p))
			paths = append(paths, p)
		}
		require.Equal(t, []string{"Music/The Band/Debut/01 Opening & Closing.mp3", "Music/Zoë/AC:DC Covers/Fête.mp3"}, paths)
		code, _, stderr = run(t, append([]string{"import", "-o", lib, fixture}, maps...)...)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "already imported")
	})

	t.Run("verbose", func(t *testing.T) {
		folder, lib, maps := library(t)
		code, stdout, stderr := run(t, append([]string{"import", "-v", "-o", lib, fixture}, maps...)...)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "  missing files:\n    Nobody - Gone ("+filepath.Join(folder, "Music", "gone.mp3")+")\n    On the disk ("+filepath.Join(folder, "Disk", "Crates", "disk.wav")+")\n")
		require.Contains(t, stdout, "  files outside the library folder:\n    Elsewhere ("+filepath.FromSlash("/Users/dj/Downloads/away.mp3")+")\n")
		require.Contains(t, stdout, "    Sets/Friday: Macintosh HD/:Users/:dj/:Music/:never.mp3 (unknown)\n")
		require.Contains(t, stdout, "  smart playlists:\n    Fast\n", "smart playlists go by name, as in an XML import")
	})

	t.Run("track with no file", func(t *testing.T) {
		folder := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(folder, "a.mp3"), nil, 0o644))
		nml := filepath.Join(t.TempDir(), "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<NML VERSION="19"><COLLECTION>`+
			`<ENTRY TITLE="Here"><LOCATION DIR="/:Users/:dj/:" FILE="a.mp3" VOLUME="HD"></LOCATION></ENTRY>`+
			`<ENTRY TITLE="Nowhere"><LOCATION DIR="/:Users/:dj/:" VOLUME="HD"></LOCATION></ENTRY>`+
			`</COLLECTION></NML>`), 0o644))
		code, stdout, stderr := run(t, "import", "-v", "-o", filepath.Join(folder, "main.cdb"), "-map", "/Users/dj="+folder, nml)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "  skipped 1 track with no file\n  tracks with no file:\n    Nowhere (HD/:Users/:dj/:)\n", "worded as in an XML import")
	})

	t.Run("analysis in a file", func(t *testing.T) {
		folder := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(folder, "a.mp3"), trmdtest.MP3(trmdtest.Encode(trmd.Analysis{BPM: 120, Cues: []trmd.Cue{{Type: trmd.CueTypeGrid}}, Playtime: 3})), 0o644))
		nml := filepath.Join(t.TempDir(), "collection.nml")
		require.NoError(t, os.WriteFile(nml, []byte(`<NML VERSION="19"><COLLECTION>`+
			`<ENTRY TITLE="Here"><LOCATION DIR="/:Users/:dj/:" FILE="a.mp3" VOLUME="HD"></LOCATION><MUSICAL_KEY VALUE="21"></MUSICAL_KEY></ENTRY>`+
			`</COLLECTION></NML>`), 0o644))
		code, stdout, stderr := run(t, "import", "-v", "-o", filepath.Join(folder, "main.cdb"), "-map", "/Users/dj="+folder, nml)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "  selected analyses: 1 from the file (no tempo or grid in the collection), 1 key taken from the other\n")
		require.Contains(t, stdout, "  keys taken from the other:\n    Here ("+filepath.Join(folder, "a.mp3")+")\n")
	})

	t.Run("no maps", func(t *testing.T) {
		_, lib, maps := library(t)
		code, _, stderr := run(t, "import", "-o", lib, fixture)
		require.Equal(t, 1, code)
		require.Contains(t, stderr, "no file found for any entry of "+fixture)
		require.Contains(t, stderr, "use -map to say where its files are now")
		require.NoFileExists(t, lib)
		code, stdout, stderr := run(t, append([]string{"import", "-o", lib, fixture}, maps...)...)
		require.Zero(t, code, stderr)
		require.Contains(t, stdout, "5 tracks and 7 playlists imported")
	})

	t.Run("runs again", func(t *testing.T) {
		_, lib, maps := library(t)
		var out, errs bytes.Buffer
		tool := New(&out, &errs)
		require.Zero(t, tool.Run(t.Context(), append([]string{"import", "-o", lib, fixture}, maps...), &out, &errs), errs.String())
		music := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(music, "a.mp3"), []byte("not audio"), 0o644))
		require.Zero(t, tool.Run(t.Context(), []string{"import", "-o", filepath.Join(t.TempDir(), "main.cdb"), music}, &out, &errs), "the -map of the first run is gone: %s", errs.String())
	})

	t.Run("analyze with the files gone", func(t *testing.T) {
		fakePath(t)
		folder, lib, maps := library(t)
		code, _, stderr := run(t, append([]string{"import", "-o", lib, fixture}, maps...)...)
		require.Zero(t, code, stderr)
		require.NoError(t, os.RemoveAll(filepath.Join(folder, "Music")))
		code, stdout, stderr := run(t, append([]string{"import", "-analyze", "-o", lib, fixture}, maps...)...)
		require.Zero(t, code)
		require.NotContains(t, stdout, "analyzing")
		require.Equal(t, "cdb: no track files under "+folder+" to analyze; keep the library in the folder the collection was imported into\n", stderr)
	})

	t.Run("analyze", func(t *testing.T) {
		fakePath(t)
		_, lib, maps := library(t)
		code, stdout, stderr := run(t, append([]string{"import", "-analyze", "-o", lib, fixture}, maps...)...)
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "5 tracks and 7 playlists imported")
		require.Contains(t, stdout, "  analyzing: 5 of 5 tracks\n")
		require.Equal(t, "deadbea7: track 1: broken\n", stderr)
		code, stdout, _ = run(t, append([]string{"import", "-analyze", "-o", lib, fixture}, maps...)...)
		require.Equal(t, 1, code)
		require.Contains(t, stdout, "already imported from "+fixture)
		require.Contains(t, stdout, "  analyzing: 5 of 5 tracks\n")
	})
}
