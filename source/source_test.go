package source

import (
	"bytes"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/folder"
	"github.com/DEADBA5E/CDB/internal/v2test"
)

func writeMP3(t *testing.T, path, title string) {
	t.Helper()
	text := append([]byte{3}, title...)
	b := append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(10 + len(text)), 'T', 'I', 'T', '2', 0, 0, 0, byte(len(text)), 0, 0}, text...)
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, bytes.Repeat(frame, 20)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func music(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeMP3(t, filepath.Join(root, "a.mp3"), "A")
	writeMP3(t, filepath.Join(root, "sub", "b.mp3"), "B")
	return root
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func exec(t *testing.T, lib, query string, args ...any) {
	t.Helper()
	db, err := cdb.Open(t.Context(), lib)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func setSource(t *testing.T, lib, uri string) {
	t.Helper()
	exec(t, lib, "UPDATE catalogs SET source_uri = ? WHERE kind = 'folder'", uri)
}

func imported(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "music.cdb")
	db, err := cdb.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := folder.Sync(t.Context(), db, root); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolve(t *testing.T) {
	root := music(t)
	lib := imported(t, root)
	fresh := music(t)
	t.Run("source", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			src  string
			want Source
		}{
			{name: "library", src: lib, want: Source{Exists: true, Library: lib, Music: root, Root: root}},
			{name: "folder", src: root, want: Source{Exists: true, Library: lib, Music: root, Root: root}},
			{name: "subfolder", src: filepath.Join(root, "sub"), want: Source{Exists: true, Library: lib, Music: root, Root: root, Scopes: []string{"sub"}}},
			{name: "file-in-library", src: filepath.Join(root, "sub", "b.mp3"), want: Source{Exists: true, Library: lib, Music: root, Root: root, Scopes: []string{"sub/b.mp3"}}},
			{name: "new-folder", src: fresh, want: Source{Library: filepath.Join(fresh, "main.cdb"), Music: fresh, Root: fresh}},
			{name: "lone-file", src: filepath.Join(fresh, "a.mp3"), want: Source{Library: filepath.Join(fresh, "a.mp3.cdb"), Music: filepath.Join(fresh, "a.mp3"), Root: fresh}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := Resolve(t.Context(), []string{tc.src})
				if err != nil {
					t.Fatal(err)
				}
				if tc.want.Scopes == nil {
					tc.want.Scopes = []string{""}
				}
				if g := got[0]; len(got) != 1 || g.Exists != tc.want.Exists || g.Library != tc.want.Library || g.Root != tc.want.Root || g.Music != tc.want.Music || strings.Join(g.Scopes, "|") != strings.Join(tc.want.Scopes, "|") {
					t.Errorf("got %+v, want %+v", got, tc.want)
				}
			})
		}
	})
	t.Run("several-libraries", func(t *testing.T) {
		dir := music(t)
		imported(t, dir)
		if err := os.Rename(filepath.Join(dir, "music.cdb"), filepath.Join(dir, "old.cdb")); err != nil {
			t.Fatal(err)
		}
		imported(t, dir)
		for _, src := range []string{dir, filepath.Join(dir, "sub"), filepath.Join(dir, "a.mp3")} {
			if _, err := Resolve(t.Context(), []string{src}); err == nil || !strings.Contains(err.Error(), "several libraries") {
				t.Errorf("%s: error %v", src, err)
			}
		}
	})
	t.Run("several-folders", func(t *testing.T) {
		dir, other := music(t), music(t)
		lib := imported(t, dir)
		db, err := cdb.Open(t.Context(), lib)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := folder.Sync(t.Context(), db, other); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		for _, src := range []string{dir, lib, filepath.Join(dir, "sub")} {
			if _, err := Resolve(t.Context(), []string{src}); err == nil || !strings.Contains(err.Error(), "several folders") {
				t.Errorf("%s: error %v", src, err)
			}
		}
		parent := filepath.Dir(dir)
		fresh := filepath.Join(parent, "fresh")
		writeMP3(t, filepath.Join(fresh, "c.mp3"), "C")
		if err := os.Rename(lib, filepath.Join(parent, "all.cdb")); err != nil {
			t.Fatal(err)
		}
		if got, err := Resolve(t.Context(), []string{fresh}); err != nil || got[0].Library != filepath.Join(fresh, "main.cdb") {
			t.Errorf("unrelated folder: got %+v, %v", got, err)
		}
		if _, err := Resolve(t.Context(), []string{dir}); err == nil || !strings.Contains(err.Error(), "several folders") {
			t.Errorf("covered folder: error %v", err)
		}
	})
	t.Run("imported-elsewhere", func(t *testing.T) {
		dir, other := music(t), music(t)
		away := filepath.Join(other, "away.cdb")
		if err := os.Rename(imported(t, dir), away); err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(t.Context(), []string{other}); err == nil || !strings.Contains(err.Error(), "give the .cdb itself") {
			t.Errorf("folder: error %v", err)
		}
		if got, err := Resolve(t.Context(), []string{away}); err != nil || got[0].Music != dir {
			t.Errorf("library: got %+v, %v", got, err)
		}
	})
	t.Run("several-sources", func(t *testing.T) {
		got, err := Resolve(t.Context(), []string{filepath.Join(root, "a.mp3"), fresh, filepath.Join(root, "sub")})
		if err != nil || len(got) != 2 || strings.Join(got[0].Scopes, "|") != "a.mp3|sub" {
			t.Fatalf("got %+v, %v", got, err)
		}
		db, err := got[0].Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := got[1].Open(t.Context()); err == nil || !strings.Contains(err.Error(), "no library yet") {
			t.Errorf("open a new library: error %v", err)
		}
	})
	t.Run("moved", func(t *testing.T) {
		dir := music(t)
		for _, name := range []string{"c.mp3", "d.mp3", "e.mp3"} {
			writeMP3(t, filepath.Join(dir, name), name)
		}
		imported(t, dir)
		for _, name := range []string{"c.mp3", "d.mp3", "e.mp3"} {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		imported(t, dir)
		to := dir + "-moved"
		if err := os.Rename(dir, to); err != nil {
			t.Fatal(err)
		}
		for _, src := range []string{to, filepath.Join(to, "music.cdb")} {
			got, err := Resolve(t.Context(), []string{src})
			if err != nil || got[0].Root != to || got[0].Music != to {
				t.Errorf("%s: got %+v, %v", src, got, err)
			}
		}
		empty := t.TempDir()
		imported(t, empty)
		if err := os.Rename(empty, empty+"-moved"); err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(t.Context(), []string{empty + "-moved"}); err != nil {
			t.Errorf("empty library: %v", err)
		}
	})
	t.Run("empty-folder-gone", func(t *testing.T) {
		parent, empty := music(t), t.TempDir()
		if err := os.Rename(imported(t, empty), filepath.Join(parent, "x.cdb")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(empty); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(parent, "sub")
		if got, err := Resolve(t.Context(), []string{sub}); err != nil || got[0].Library != filepath.Join(sub, "main.cdb") {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("library-above", func(t *testing.T) {
		parent := music(t)
		sub, other := filepath.Join(parent, "sub"), filepath.Join(parent, "other.cdb")
		if err := os.WriteFile(other, []byte("not a library"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := Resolve(t.Context(), []string{sub}); err != nil || got[0].Library != filepath.Join(sub, "main.cdb") {
			t.Errorf("another kind of file: got %+v, %v", got, err)
		}
		if err := os.Remove(other); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(imported(t, parent), 0); err != nil {
			t.Fatal(err)
		}
		if os.Geteuid() == 0 {
			t.Skip("root can read every file")
		}
		if got, err := Resolve(t.Context(), []string{sub}); err == nil {
			t.Errorf("unreadable library: got %+v", got)
		}
	})
	t.Run("overlapping-new", func(t *testing.T) {
		sub, file := filepath.Join(fresh, "sub"), filepath.Join(fresh, "a.mp3")
		for _, args := range [][]string{{fresh, sub, file}, {sub, file, fresh}} {
			got, err := Resolve(t.Context(), args)
			if err != nil || len(got) != 1 || got[0].Library != filepath.Join(fresh, "main.cdb") || got[0].Scopes[0] != "" {
				t.Errorf("%v: got %+v, %v", args, got, err)
			}
		}
	})
	t.Run("other-spelling", func(t *testing.T) {
		dir := music(t)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		sources := []string{filepath.Join(link, "sub")}
		if upper := filepath.Join(filepath.Dir(dir), strings.ToUpper(filepath.Base(dir)), "SUB"); exists(upper) {
			sources = append(sources, upper)
		}
		if other := filepath.Join(dir, "SUB"); exists(other) {
			sources = append(sources, other)
		}
		lib := imported(t, dir)
		for _, src := range sources {
			got, err := Resolve(t.Context(), []string{src})
			if err != nil || got[0].Library != lib || got[0].Scopes[0] != "sub" {
				t.Errorf("%s: got %+v, %v", src, got, err)
			}
		}
		setSource(t, lib, "file://"+filepath.ToSlash(link))
		got, err := Resolve(t.Context(), []string{filepath.Join(dir, "sub")})
		if err != nil || got[0].Library != lib || got[0].Scopes[0] != "sub" {
			t.Errorf("recorded through a symlink: got %+v, %v", got, err)
		}
	})
	t.Run("symlinked-library", func(t *testing.T) {
		dir := music(t)
		if err := os.Symlink(filepath.Join(t.TempDir(), "unplugged.cdb"), filepath.Join(dir, "music.cdb")); err != nil {
			t.Fatal(err)
		}
		if got, err := Resolve(t.Context(), []string{dir}); err == nil || !strings.Contains(err.Error(), "music.cdb is a symlink") {
			t.Errorf("got %+v, %v", got, err)
		}
		if err := os.Rename(imported(t, music(t)), filepath.Join(dir, "main.cdb")); err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(t.Context(), []string{dir}); err == nil || strings.Contains(err.Error(), "is a symlink") {
			t.Errorf("a real library beside it: %v", err)
		}
	})
	t.Run("symlinked-library-in-a-covered-folder", func(t *testing.T) {
		dir := music(t)
		lib := imported(t, dir)
		sub := filepath.Join(dir, "Linked")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(lib, filepath.Join(sub, "main.cdb")); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(t.Context(), []string{sub})
		if err != nil || len(got) != 1 || got[0].Library != lib || strings.Join(got[0].Scopes, ",") != "Linked" {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("symlinked-sidecar", func(t *testing.T) {
		dir := music(t)
		if err := os.Symlink(filepath.Join(t.TempDir(), "a.mp3.cdb"), filepath.Join(dir, "a.mp3.cdb")); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(t.Context(), []string{dir})
		if err != nil || len(got) != 1 || got[0].Exists || got[0].Library != filepath.Join(dir, DefaultLibrary) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("not-from-a-folder", func(t *testing.T) {
		dir := music(t)
		lib := filepath.Join(dir, "music.cdb")
		db, err := cdb.Open(t.Context(), lib)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{dir, ""} {
			for _, src := range []string{dir, lib} {
				got, err := Resolve(t.Context(), []string{src})
				if err != nil || got[0].Music != want || got[0].Root != dir {
					t.Errorf("%s: got %+v, %v, want source %q", src, got, err, want)
				}
			}
			if want != "" {
				imported(t, dir)
				exec(t, lib, "UPDATE catalogs SET kind = 'onelib' WHERE kind = 'folder'")
			}
		}
	})
	t.Run("unplugged", func(t *testing.T) {
		dir := music(t)
		away := filepath.Join(t.TempDir(), "away.cdb")
		if err := os.Rename(imported(t, dir), away); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, dir+"-gone"); err != nil {
			t.Fatal(err)
		}
		for _, src := range []string{away, filepath.Dir(away)} {
			if _, err := Resolve(t.Context(), []string{src}); err == nil || !strings.Contains(err.Error(), "is not there") {
				t.Errorf("%s: error %v", src, err)
			}
		}
	})
}

func levelOf(t *testing.T, path string) int64 {
	t.Helper()
	db, err := cdb.OpenQuick(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	level, err := cdb.Level(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return level
}

func TestOlderLevel(t *testing.T) {
	lib := v2test.File(t, "..", "")
	dir := filepath.Dir(lib)
	music := filepath.Join(dir, "Album", "a.mp3")
	writeMP3(t, music, "A")
	raw, err := sql.Open("sqlite", lib)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("INSERT INTO catalogs (uuid, kind, name, source_uri) VALUES ('00000000-0000-7000-8000-00000000d0f0', 'folder', 'Music', ?)", (&url.URL{Path: filepath.ToSlash(dir), Scheme: "file"}).String()); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(lib)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("resolve", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			src  string
		}{
			{name: "library", src: lib},
			{name: "audio file", src: music},
			{name: "folder", src: filepath.Dir(music)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sources, err := Resolve(t.Context(), []string{tc.src})
				if err != nil || sources[0].Library != real {
					t.Fatalf("Resolve(%s) = %v, %v, want %s", tc.src, sources, err, real)
				}
				if level := levelOf(t, lib); level != 2 {
					t.Fatalf("level %d, want 2", level)
				}
			})
		}
	})

	t.Run("sync migrates", func(t *testing.T) {
		sources, err := Resolve(t.Context(), []string{dir})
		if err != nil {
			t.Fatal(err)
		}
		db, _, err := sources[0].Sync(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if level := levelOf(t, lib); level <= 2 {
			t.Fatalf("level %d after a sync, want more than 2", level)
		}
		ro, err := cdb.OpenQuick(t.Context(), lib)
		if err != nil {
			t.Fatal(err)
		}
		if err := ro.Close(); err != nil {
			t.Fatal(err)
		}
	})
}
