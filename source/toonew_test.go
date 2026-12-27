package source

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/cockroachdb/errors"
)

func TestTooNew(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "main.cdb")
	db, err := cdb.Open(t.Context(), lib)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO catalogs (uuid, kind, name, source_uri) VALUES ('00000000-0000-7000-8000-00000000d0f0', 'folder', 'Music', ?);
CREATE TABLE IF NOT EXISTS meta (id INTEGER PRIMARY KEY CHECK (id = 1), min_reader_level INTEGER NOT NULL DEFAULT 0);
INSERT OR REPLACE INTO meta (id, min_reader_level) VALUES (1, 999);
INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)`, (&url.URL{Path: filepath.ToSlash(dir), Scheme: "file"}).String()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	music := filepath.Join(dir, "Album", "a.mp3")
	writeMP3(t, music, "A")

	t.Run("resolve", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			src  string
		}{
			{name: "audio file", src: music},
			{name: "folder", src: filepath.Dir(music)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := Resolve(t.Context(), []string{tc.src}); !errors.Is(err, cdb.ErrTooNew) {
					t.Fatalf("Resolve(%s) = %v, want ErrTooNew", tc.src, err)
				}
				if _, err := os.Stat(music + Ext); !os.IsNotExist(err) {
					t.Fatalf("sidecar: %v", err)
				}
			})
		}
	})
}
