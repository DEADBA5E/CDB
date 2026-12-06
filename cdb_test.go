package cdb_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/DEADBA5E/CDB"
)

func TestExt(t *testing.T) {
	t.Run("namespaces", func(t *testing.T) {
		ext, err := cdb.ExtSet(nil, "a", map[string]int{"x": 1})
		if err != nil {
			t.Fatal(err)
		}
		if ext, err = cdb.ExtSet(ext, "b", "y"); err != nil {
			t.Fatal(err)
		}
		if *ext != `{"a":{"x":1},"b":"y"}` {
			t.Fatalf("ext = %s", *ext)
		}
		var b string
		if ok, err := cdb.ExtGet(ext, "b", &b); !ok || err != nil || b != "y" {
			t.Fatalf("ExtGet(b) = %v, %v, %q", ok, err, b)
		}
		if ext, err = cdb.ExtSet(ext, "a", nil); err != nil {
			t.Fatal(err)
		}
		if ext, err = cdb.ExtSet(ext, "b", nil); err != nil || ext != nil {
			t.Fatalf("ext = %v, %v; want nil", ext, err)
		}
	})
}

func TestSidecar(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	main, err := cdb.Open(ctx, filepath.Join(dir, "main.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	trackUUID := cdb.ID("test", "track")
	title, path := "Title", "Contents/a.mp3"
	analysis := cdb.Analysis{Engine: "bea7", Selected: 1, TrackUuid: trackUUID, Uuid: cdb.ID("test", "bea7")}
	beats := cdb.NewAsset(&trackUUID, cdb.AssetBeats, "beats.json", []byte(`[[1,12800,0,0]]`))
	beats.AnalysisUuid = &analysis.Uuid
	lib := cdb.Library{
		Analyses: []cdb.Analysis{analysis},
		Assets:   []cdb.Asset{beats, cdb.NewAsset(&trackUUID, cdb.AssetVisualizer, "viz.js", []byte("export default {}"))},
		Tracks:   []cdb.Track{{FilePath: &path, Title: &title, Uuid: trackUUID}, {Uuid: cdb.ID("test", "other")}},
	}
	if err := cdb.Save(ctx, main, lib); err != nil {
		t.Fatal(err)
	}
	side := cdb.SidecarPath(filepath.Join(dir, "a.mp3"))
	if err := cdb.WriteSidecar(ctx, main, trackUUID, side); err != nil {
		t.Fatal(err)
	}

	t.Run("write", func(t *testing.T) {
		conn, err := cdb.Open(ctx, side)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		got, err := cdb.Load(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Tracks) != 1 || len(got.Analyses) != 1 || len(got.Assets) != 2 {
			t.Fatalf("sidecar has %d tracks, %d analyses, %d assets; want 1, 1, 2", len(got.Tracks), len(got.Analyses), len(got.Assets))
		}
	})

	t.Run("read", func(t *testing.T) {
		other, err := cdb.Open(ctx, filepath.Join(dir, "other.cdb"))
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		stale := cdb.Analysis{Engine: "old", Selected: 1, TrackUuid: trackUUID, Uuid: cdb.ID("test", "old")}
		if err := cdb.Save(ctx, other, cdb.Library{Analyses: []cdb.Analysis{stale}, Tracks: []cdb.Track{{Uuid: trackUUID}}}); err != nil {
			t.Fatal(err)
		}
		if err := cdb.ReadSidecar(ctx, other, side); err != nil {
			t.Fatal(err)
		}
		got, err := cdb.Load(ctx, other)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Tracks) != 1 || *got.Tracks[0].Title != title {
			t.Fatalf("tracks = %+v", got.Tracks)
		}
		if len(got.Analyses) != 1 || got.Analyses[0].Engine != "bea7" || len(got.Assets) != 2 {
			t.Fatalf("got %d analyses (%+v), %d assets; want the sidecar's", len(got.Analyses), got.Analyses, len(got.Assets))
		}
	})
}
