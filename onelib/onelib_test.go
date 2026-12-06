package onelib_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/onelib"
)

const fixture = "../testdata/wired"

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

var update = flag.Bool("update", false, "rewrite golden files")

func TestCipher(t *testing.T) {
	t.Run("roundtrip", func(t *testing.T) {
		enc, err := os.ReadFile(filepath.Join(fixture, onelib.LibraryPath))
		if err != nil {
			t.Fatal(err)
		}
		plain, err := onelib.Decrypt(enc)
		if err != nil {
			t.Fatal(err)
		}
		again, err := onelib.Encrypt(plain)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(again, enc) {
			t.Fatal("Encrypt reused the salt and IVs")
		}
		got, err := onelib.Decrypt(again)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatal("Decrypt(Encrypt(plain)) != plain")
		}
	})

	t.Run("tampered", func(t *testing.T) {
		enc, err := os.ReadFile(filepath.Join(fixture, onelib.LibraryPath))
		if err != nil {
			t.Fatal(err)
		}
		enc[5000] ^= 1
		if _, err := onelib.Decrypt(enc); err == nil {
			t.Fatal("Decrypt accepted a tampered page")
		}
	})
}

func TestWired(t *testing.T) {
	ctx := context.Background()
	db, err := cdb.Open(ctx, filepath.Join(t.TempDir(), "wired.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := onelib.Import(ctx, db, fixture); err != nil {
		t.Fatal(err)
	}

	t.Run("golden", func(t *testing.T) {
		lib, err := cdb.Load(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, "../testdata/wired.golden.json", lib)
	})

	t.Run("roundtrip", func(t *testing.T) {
		out := t.TempDir()
		if err := onelib.Export(ctx, db, out); err != nil {
			t.Fatal(err)
		}
		want, err := onelib.ReadFile(ctx, filepath.Join(fixture, onelib.LibraryPath))
		if err != nil {
			t.Fatal(err)
		}
		got, err := onelib.ReadFile(ctx, filepath.Join(out, onelib.LibraryPath))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Schema, want.Schema) {
			t.Errorf("schema = %q; want %q", got.Schema, want.Schema)
		}
		for name, w := range want.Tables {
			g := got.Tables[name]
			if g == nil {
				t.Errorf("table %s missing", name)
				continue
			}
			if len(g.Rows) != len(w.Rows) {
				t.Errorf("table %s: %d rows; want %d", name, len(g.Rows), len(w.Rows))
				continue
			}
			for i := range w.Rows {
				if !reflect.DeepEqual(g.Rows[i], w.Rows[i]) {
					t.Errorf("table %s row %d:\n got %v\nwant %v", name, i, g.Rows[i], w.Rows[i])
				}
			}
		}
		for _, p := range []string{
			"PIONEER/Artwork/00001/b1.jpg",
			"PIONEER/Artwork/00001/b1_m.jpg",
			"PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.2EX",
			"PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.DAT",
			"PIONEER/USBANLZ/P03F/000022D7/ANLZ0000.EXT",
		} {
			w, err := os.ReadFile(filepath.Join(fixture, p))
			if err != nil {
				t.Fatal(err)
			}
			g, err := os.ReadFile(filepath.Join(out, p))
			if err != nil {
				t.Errorf("%s: %v", p, err)
				continue
			}
			if !bytes.Equal(g, w) {
				t.Errorf("%s differs", p)
			}
		}
	})
}

func golden(t *testing.T, path string, lib cdb.Library) {
	t.Helper()
	for i := range lib.Assets {
		lib.Assets[i].Data = nil
	}
	raw, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	got := uuidPattern.ReplaceAllFunc(append(raw, '\n'), func(u []byte) []byte {
		if _, ok := ids[string(u)]; !ok {
			ids[string(u)] = fmt.Sprintf("uuid-%d", len(ids)+1)
		}
		return []byte(ids[string(u)])
	})
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs; rerun with -update and review the diff", path)
	}
}

func TestNative(t *testing.T) {
	ctx := context.Background()
	src, err := cdb.Open(ctx, filepath.Join(t.TempDir(), "native.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	trackUUID, cueUUID, playlistUUID, bankUUID := cdb.NewID(), cdb.NewID(), cdb.NewID(), cdb.NewID()
	path, title, artist, album, key, genre := "Contents/a/b.flac", "Title", "Artist", "Album", "2A", "Techno"
	tempo, added := int64(12800), cdb.NewTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	start, comment := int64(1_500_000), "drop"
	name := "Set"
	lib := cdb.Library{
		Assets: []cdb.Asset{cdb.NewAsset(&trackUUID, cdb.AssetShader, "shaders/b.glsl", []byte("void main(){}"))},
		Cues:   []cdb.Cue{{Comment: &comment, Kind: cdb.CueHotD, StartUs: &start, TrackUuid: trackUUID, Uuid: cueUUID}},
		PlaylistItems: []cdb.PlaylistItem{
			{PlaylistUuid: playlistUUID, Position: 1, TrackUuid: &trackUUID},
			{CueUuid: ptr(cueUUID), PlaylistUuid: bankUUID, Position: 1},
		},
		Playlists: []cdb.Playlist{
			{Kind: cdb.PlaylistPlaylist, Name: &name, Uuid: playlistUUID},
			{Kind: cdb.PlaylistHotCues, Name: &name, Uuid: bankUUID},
		},
		Tracks: []cdb.Track{{AddedAt: &added, Album: &album, AlbumArtist: &artist, Artist: &artist, FilePath: &path, Genre: &genre, Key: &key, Tempo: &tempo, Title: &title, Uuid: trackUUID}},
	}
	if err := cdb.Save(ctx, src, lib); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := onelib.Export(ctx, src, out); err != nil {
		t.Fatal(err)
	}
	dst, err := cdb.Open(ctx, filepath.Join(t.TempDir(), "again.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	got, err := onelib.Import(ctx, dst, out)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("tracks", func(t *testing.T) {
		if len(got.Tracks) != 1 {
			t.Fatalf("%d tracks; want 1", len(got.Tracks))
		}
		g, w := got.Tracks[0], lib.Tracks[0]
		g.Ext, g.Uuid, w.Uuid = nil, "", ""
		g.Color, g.Lyricist = nil, nil
		w.FileSize, w.Bitrate = g.FileSize, g.Bitrate
		gj, _ := json.Marshal(g)
		wj, _ := json.Marshal(w)
		if !bytes.Equal(gj, wj) {
			t.Errorf("track\n got %s\nwant %s", gj, wj)
		}
	})

	t.Run("playlists", func(t *testing.T) {
		if len(got.Playlists) != 2 || len(got.PlaylistItems) != 2 || len(got.Cues) != 1 {
			t.Fatalf("%d playlists, %d items, %d cues; want 2, 2, 1", len(got.Playlists), len(got.PlaylistItems), len(got.Cues))
		}
		if *got.Cues[0].Comment != comment || *got.Cues[0].StartUs != start {
			t.Errorf("cue = %+v", got.Cues[0])
		}
	})

	t.Run("assets", func(t *testing.T) {
		if _, err := os.Stat(filepath.Join(out, "shaders/b.glsl")); err != nil {
			t.Errorf("shader not exported: %v", err)
		}
	})
}

func ptr[T any](v T) *T {
	return &v
}
