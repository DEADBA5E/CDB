package cdb_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	trackUUID := cdb.NewID()
	title, path := "Title", "Contents/a.mp3"
	analysis := cdb.Analysis{Engine: "bea7", Selected: 1, TrackUuid: trackUUID, Uuid: cdb.NewID()}
	beats := cdb.NewAsset(&trackUUID, cdb.AssetBeats, "beats.json", []byte(`[[1,12800,0,0]]`))
	beats.AnalysisUuid = &analysis.Uuid
	lib := cdb.Library{
		Analyses: []cdb.Analysis{analysis},
		Assets:   []cdb.Asset{beats, cdb.NewAsset(&trackUUID, cdb.AssetVisualizer, "viz.js", []byte("export default {}"))},
		Tracks:   []cdb.Track{{FilePath: &path, Title: &title, Uuid: trackUUID}, {Uuid: cdb.NewID()}},
	}
	if err := cdb.Save(ctx, main, lib); err != nil {
		t.Fatal(err)
	}
	side := cdb.SidecarPath(filepath.Join(dir, "Who Are You?.mp3"))
	if err := cdb.WriteSidecar(ctx, main, trackUUID, side); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(side)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(side, 0o444); err != nil {
		t.Fatal(err)
	}

	t.Run("write", func(t *testing.T) {
		copied := filepath.Join(t.TempDir(), "copy.cdb")
		if err := os.WriteFile(copied, written, 0o644); err != nil {
			t.Fatal(err)
		}
		conn, err := cdb.Open(ctx, copied)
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
		stale := cdb.Analysis{Engine: "old", Selected: 1, TrackUuid: trackUUID, Uuid: cdb.NewID()}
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
		after, err := os.ReadFile(side)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, written) {
			t.Error("ReadSidecar changed the sidecar file")
		}
	})

	t.Run("selection", func(t *testing.T) {
		dir := t.TempDir()
		open := func(name string, selected int64) *sql.DB {
			db, err := cdb.Open(ctx, filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			lib := cdb.Library{
				Analyses: []cdb.Analysis{
					{Engine: "bea7", Selected: selected, TrackUuid: trackUUID, Uuid: "a"},
					{Engine: "rekordbox", Selected: 1 - selected, TrackUuid: trackUUID, Uuid: "b"},
				},
				Tracks: []cdb.Track{{Uuid: trackUUID}},
			}
			if err := cdb.Save(ctx, db, lib); err != nil {
				t.Fatal(err)
			}
			return db
		}
		lib, src := open("lib.cdb", 0), open("src.cdb", 1)
		path := filepath.Join(dir, "side.cdb")
		if err := cdb.WriteSidecar(ctx, src, trackUUID, path); err != nil {
			t.Fatal(err)
		}
		if err := cdb.ReadSidecar(ctx, lib, path); err != nil {
			t.Fatal(err)
		}
		got, err := cdb.Load(ctx, lib)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range got.Analyses {
			if (a.Selected == 1) != (a.Uuid == "a") {
				t.Errorf("analysis %s selected = %d", a.Uuid, a.Selected)
			}
		}
	})

	t.Run("scope", func(t *testing.T) {
		otherTrack := lib.Tracks[1].Uuid
		victim := cdb.Analysis{Engine: "victim", TrackUuid: otherTrack, Uuid: cdb.NewID()}
		if err := cdb.Save(ctx, main, cdb.Library{Analyses: []cdb.Analysis{victim}}); err != nil {
			t.Fatal(err)
		}
		forged := filepath.Join(t.TempDir(), "forged.cdb")
		if err := os.WriteFile(forged, written, 0o644); err != nil {
			t.Fatal(err)
		}
		conn, err := cdb.Open(ctx, forged)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			t.Fatal(err)
		}
		err = cdb.Save(ctx, conn, cdb.Library{Analyses: []cdb.Analysis{
			{Engine: "forged", TrackUuid: otherTrack, Uuid: cdb.NewID()},
			{Engine: "stolen", TrackUuid: trackUUID, Uuid: victim.Uuid},
		}})
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := cdb.ReadSidecar(ctx, main, forged); err != nil {
			t.Fatal(err)
		}
		got, err := cdb.Load(ctx, main)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range got.Analyses {
			if a.Engine == "forged" {
				t.Error("ReadSidecar copied another track's analysis")
			}
			if a.Uuid == victim.Uuid && (a.TrackUuid != otherTrack || a.Engine != "victim") {
				t.Errorf("ReadSidecar rewrote another track's analysis: %+v", a)
			}
		}
	})

	t.Run("tracks", func(t *testing.T) {
		if err := cdb.ReadSidecar(ctx, main, filepath.Join(dir, "main.cdb")); err == nil {
			t.Error("ReadSidecar accepted a whole library")
		}
	})

	t.Run("version", func(t *testing.T) {
		newer := filepath.Join(t.TempDir(), "newer.cdb")
		if err := os.WriteFile(newer, written, 0o644); err != nil {
			t.Fatal(err)
		}
		conn, err := cdb.Connect(newer)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)")
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := cdb.ReadSidecar(ctx, main, newer); err == nil {
			t.Error("ReadSidecar accepted a newer schema version")
		}
	})
}

func TestKeys(t *testing.T) {
	t.Run("names", func(t *testing.T) {
		for name, want := range map[string]string{"A": "11B", "Abm": "1A", "C": "8B", "C#": "3B", "D#m": "2A", "Dbm": "12A", "Dm": "7A", "F#m": "11A", "Gb": "2B"} {
			t.Run(name, func(t *testing.T) {
				if got, ok := cdb.KeyFromName(name); !ok || got != want {
					t.Fatalf("KeyFromName(%q) = %q, %v; want %q", name, got, ok, want)
				}
			})
		}
	})

	t.Run("roundtrip", func(t *testing.T) {
		for code := range 24 {
			camelot, ok := cdb.KeyFromRekordboxCode(code)
			if !ok {
				t.Fatalf("KeyFromRekordboxCode(%d) failed", code)
			}
			name, _ := cdb.KeyName(camelot)
			back, _ := cdb.KeyFromName(name)
			got, _ := cdb.RekordboxKeyCode(back)
			if back != camelot || got != code {
				t.Errorf("code %d -> %s -> %s -> %s -> %d", code, camelot, name, back, got)
			}
		}
	})
}

func TestCueKinds(t *testing.T) {
	t.Run("rekordbox", func(t *testing.T) {
		for kind, want := range map[int64]string{0: cdb.CueMemory, 1: cdb.CueHotA, 3: cdb.CueHotC, 5: cdb.CueHotD, 9: cdb.CueHotH} {
			t.Run(want, func(t *testing.T) {
				got, ok := cdb.CueKindFromRekordbox(kind)
				back, _ := cdb.RekordboxCueKind(got)
				if !ok || got != want || back != kind {
					t.Fatalf("%d -> %q -> %d; want %q", kind, got, back, want)
				}
			})
		}
	})

	t.Run("unknown", func(t *testing.T) {
		if _, ok := cdb.CueKindFromRekordbox(4); ok {
			t.Fatal("CueKindFromRekordbox(4) succeeded")
		}
	})
}

func TestMerge(t *testing.T) {
	ctx := context.Background()
	db, err := cdb.Open(ctx, filepath.Join(t.TempDir(), "lib.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keep, dupe, catalog, playlist, bank := cdb.NewID(), cdb.NewID(), cdb.NewID(), cdb.NewID(), cdb.NewID()
	keptCue, dupeCue := cdb.NewID(), cdb.NewID()
	lib := cdb.Library{
		Analyses: []cdb.Analysis{
			{Engine: "rekordbox", Selected: 1, TrackUuid: keep, Uuid: cdb.NewID()},
			{Engine: "bea7", Selected: 1, TrackUuid: dupe, Uuid: cdb.NewID()},
		},
		CatalogTracks: []cdb.CatalogTrack{
			{CatalogUuid: catalog, SourceID: "1", TrackUuid: keep, Uuid: cdb.NewID()},
			{CatalogUuid: catalog, SourceID: "2", TrackUuid: dupe, Uuid: cdb.NewID()},
		},
		Catalogs: []cdb.Catalog{{Kind: "folder", Uuid: catalog}},
		Cues: []cdb.Cue{
			{Kind: cdb.CueHotA, StartUs: new(int64(1000)), TrackUuid: keep, Uuid: keptCue},
			{Kind: cdb.CueHotA, StartUs: new(int64(1000)), TrackUuid: dupe, Uuid: dupeCue},
			{Kind: cdb.CueHotB, StartUs: new(int64(2000)), TrackUuid: dupe, Uuid: cdb.NewID()},
			{Kind: cdb.CueMemory, StartUs: new(int64(3000)), TrackUuid: keep, Uuid: cdb.NewID()},
			{Kind: cdb.CueMemory, StartUs: new(int64(3000)), TrackUuid: dupe, Uuid: cdb.NewID()},
			{Kind: cdb.CueMemory, StartUs: new(int64(4000)), TrackUuid: dupe, Uuid: cdb.NewID()},
			{EndUs: new(int64(5000)), Kind: cdb.CueMemory, StartUs: new(int64(3000)), TrackUuid: dupe, Uuid: cdb.NewID()},
		},
		PlaylistItems: []cdb.PlaylistItem{
			{PlaylistUuid: playlist, Position: 0, TrackUuid: &dupe},
			{CueUuid: &dupeCue, PlaylistUuid: bank, Position: 0},
		},
		Playlists: []cdb.Playlist{{Kind: cdb.PlaylistPlaylist, Uuid: playlist}, {Kind: cdb.PlaylistHotCues, Uuid: bank}},
		Tracks:    []cdb.Track{{Uuid: keep}, {Uuid: dupe}},
	}
	if err := cdb.Save(ctx, db, lib); err != nil {
		t.Fatal(err)
	}
	if err := cdb.Merge(ctx, db, dupe, keep); err != nil {
		t.Fatal(err)
	}
	got, err := cdb.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("sources", func(t *testing.T) {
		if len(got.Tracks) != 1 || len(got.CatalogTracks) != 2 {
			t.Fatalf("%d tracks, %d catalog tracks; want 1, 2", len(got.Tracks), len(got.CatalogTracks))
		}
		for _, ct := range got.CatalogTracks {
			if ct.TrackUuid != keep {
				t.Errorf("catalog track %s points at %s; want %s", ct.SourceID, ct.TrackUuid, keep)
			}
		}
	})

	t.Run("playlists", func(t *testing.T) {
		if *got.PlaylistItems[0].TrackUuid != keep {
			t.Errorf("playlist item points at %s; want %s", *got.PlaylistItems[0].TrackUuid, keep)
		}
	})

	t.Run("analyses", func(t *testing.T) {
		for _, a := range got.Analyses {
			if a.TrackUuid != keep || (a.Selected == 1) != (a.Engine == "rekordbox") {
				t.Errorf("analysis %s: track %s, selected %d", a.Engine, a.TrackUuid, a.Selected)
			}
		}
	})

	t.Run("cues", func(t *testing.T) {
		var kinds []string
		for _, c := range got.Cues {
			if c.TrackUuid != keep {
				t.Errorf("cue %s points at %s; want %s", c.Kind, c.TrackUuid, keep)
			}
			kinds = append(kinds, fmt.Sprintf("%s@%d", c.Kind, *c.StartUs))
		}
		slices.Sort(kinds)
		want := []string{"hot_a@1000", "hot_b@2000", "memory@3000", "memory@3000", "memory@4000"}
		if !slices.Equal(kinds, want) {
			t.Errorf("cues = %v; want %v", kinds, want)
		}
		if len(got.PlaylistItems) != 2 || got.PlaylistItems[1].CueUuid == nil || *got.PlaylistItems[1].CueUuid != keptCue {
			t.Errorf("hot cue bank items = %+v; want one pointing at %s", got.PlaylistItems, keptCue)
		}
	})

	t.Run("missing", func(t *testing.T) {
		if err := cdb.Merge(ctx, db, cdb.NewID(), keep); err == nil {
			t.Error("Merge of a missing track succeeded")
		}
	})

	t.Run("shadowed", func(t *testing.T) {
		first, second, kept, shadowed, cue := cdb.NewID(), cdb.NewID(), cdb.NewID(), cdb.NewID(), cdb.NewID()
		lib := cdb.Library{
			Analyses: []cdb.Analysis{
				{Engine: "rekordbox", TrackUuid: first, Uuid: kept},
				{Engine: "rekordbox", Selected: 1, TrackUuid: second, Uuid: shadowed},
			},
			Assets: []cdb.Asset{
				cdb.NewAsset(&first, cdb.AssetANLZ, "ANLZ0000.DAT", []byte("a")),
				cdb.NewAsset(&second, cdb.AssetANLZ, "ANLZ0000.DAT", []byte("a")),
			},
			Cues:   []cdb.Cue{{AnalysisUuid: &shadowed, Kind: cdb.CueMemory, StartUs: new(int64(9000)), TrackUuid: second, Uuid: cue}},
			Tracks: []cdb.Track{{Uuid: first}, {Uuid: second}},
		}
		lib.Assets[0].AnalysisUuid, lib.Assets[1].AnalysisUuid = &kept, &shadowed
		if err := cdb.Save(ctx, db, lib); err != nil {
			t.Fatal(err)
		}
		if err := cdb.Merge(ctx, db, second, first); err != nil {
			t.Fatal(err)
		}
		got, err := cdb.Load(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range got.Analyses {
			if a.Uuid == shadowed {
				t.Error("kept an analysis whose assets were dropped")
			}
			if a.Uuid == kept && a.Selected != 1 {
				t.Error("kept analysis not selected in place of the dropped one")
			}
		}
		i := slices.IndexFunc(got.Cues, func(c cdb.Cue) bool { return c.Uuid == cue })
		if i < 0 || got.Cues[i].AnalysisUuid == nil || *got.Cues[i].AnalysisUuid != kept {
			t.Errorf("cue lost or not moved to the kept analysis")
		}
	})

	t.Run("selection", func(t *testing.T) {
		bare, analyzed, analysis := cdb.NewID(), cdb.NewID(), cdb.NewID()
		lib := cdb.Library{
			Analyses: []cdb.Analysis{{Engine: "rekordbox", Selected: 1, TrackUuid: analyzed, Uuid: analysis}},
			Tracks:   []cdb.Track{{Uuid: bare}, {Uuid: analyzed}},
		}
		if err := cdb.Save(ctx, db, lib); err != nil {
			t.Fatal(err)
		}
		if err := cdb.Merge(ctx, db, analyzed, bare); err != nil {
			t.Fatal(err)
		}
		got, err := cdb.Load(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range got.Analyses {
			if a.Uuid == analysis && (a.TrackUuid != bare || a.Selected != 1) {
				t.Errorf("analysis: track %s, selected %d; want %s, 1", a.TrackUuid, a.Selected, bare)
			}
		}
	})
}

func TestLink(t *testing.T) {
	ctx := context.Background()
	db, err := cdb.Open(ctx, filepath.Join(t.TempDir(), "lib.cdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a, b, c := cdb.NewID(), cdb.NewID(), cdb.NewID()
	if err := cdb.Save(ctx, db, cdb.Library{Tracks: []cdb.Track{{Uuid: a}, {Uuid: b}, {Uuid: c}}}); err != nil {
		t.Fatal(err)
	}
	for _, l := range [][2]string{{b, a}, {c, b}} {
		if err := cdb.Link(ctx, db, cdb.LinkReplaces, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("cycle", func(t *testing.T) {
		if err := cdb.Link(ctx, db, cdb.LinkReplaces, a, c); err == nil {
			t.Error("Link accepted a replacement cycle")
		}
	})

	t.Run("merge", func(t *testing.T) {
		if err := cdb.Merge(ctx, db, a, c); err == nil {
			t.Error("Merge closed a replacement cycle")
		}
	})

	t.Run("version", func(t *testing.T) {
		if err := cdb.Link(ctx, db, cdb.LinkVersion, a, c); err != nil {
			t.Error(err)
		}
	})
}
