package cdb_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/v1test"
	"github.com/stretchr/testify/require"
)

func TestV1(t *testing.T) {
	const analysis = "00000000-0000-7000-8000-000000001001"

	t.Run("shape", func(t *testing.T) {
		const path = "v1/shape.json"
		db, err := sql.Open("sqlite", v1test.File(t, ".", ""))
		require.NoError(t, err)
		defer db.Close()
		shape, err := cdb.ReadShape(t.Context(), db)
		require.NoError(t, err)
		got, err := json.MarshalIndent(shape, "", "  ")
		require.NoError(t, err)
		got = append(got, '\n')
		if *update {
			require.NoError(t, os.WriteFile(path, got, 0o644))
			return
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err)
		require.True(t, string(want) == string(got), "%s is stale; run go test . -run TestV1/shape -update", path)
	})

	t.Run("opens unchanged", func(t *testing.T) {
		tests := []struct {
			name string
			open func(path string) (*sql.DB, error)
		}{
			{name: "open", open: func(path string) (*sql.DB, error) { return cdb.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return cdb.OpenQuick(t.Context(), path) }},
			{name: "read only", open: func(path string) (*sql.DB, error) { return cdb.OpenReadOnly(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := v1test.File(t, ".", "")
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				db, err := tc.open(path)
				require.NoError(t, err)
				defer db.Close()
				require.NoError(t, cdb.Validate(t.Context(), db))
				_, err = cdb.Load(t.Context(), db)
				require.NoError(t, err)
				_, err = db.Exec("DELETE FROM tracks")
				require.ErrorContains(t, err, "is a view")
				_, err = db.Exec("DELETE FROM main.tracks")
				require.ErrorContains(t, err, "readonly")
				require.NoError(t, db.Close())
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})

	t.Run("leaves pending writes", func(t *testing.T) {
		tests := []struct {
			name string
			open func(path string) (*sql.DB, error)
		}{
			{name: "open", open: func(path string) (*sql.DB, error) { return cdb.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return cdb.OpenQuick(t.Context(), path) }},
			{name: "read only", open: func(path string) (*sql.DB, error) { return cdb.OpenReadOnly(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				src, path := v1test.File(t, ".", ""), filepath.Join(t.TempDir(), "copy.cdb")
				writer, err := sql.Open("sqlite", src)
				require.NoError(t, err)
				defer writer.Close()
				writer.SetMaxOpenConns(1)
				_, err = writer.Exec("PRAGMA journal_mode=WAL; UPDATE tracks SET title='Pending'")
				require.NoError(t, err)
				before := map[string][]byte{}
				for _, suffix := range []string{"", "-wal"} {
					before[suffix], err = os.ReadFile(src + suffix)
					require.NoError(t, err)
					require.NotEmpty(t, before[suffix])
					require.NoError(t, os.WriteFile(path+suffix, before[suffix], 0o644))
				}
				db, err := tc.open(path)
				require.NoError(t, err)
				defer db.Close()
				tracks, err := cdb.New(db).ListTracks(t.Context())
				require.NoError(t, err)
				require.Equal(t, "Pending", *tracks[0].Title)
				require.NoError(t, db.Close())
				for suffix, want := range before {
					got, err := os.ReadFile(path + suffix)
					require.NoError(t, err)
					require.Equal(t, want, got, suffix)
				}
			})
		}
	})

	t.Run("leaves an interrupted write", func(t *testing.T) {
		tests := []struct {
			name string
			open func(path string) (*sql.DB, error)
		}{
			{name: "open", open: func(path string) (*sql.DB, error) { return cdb.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return cdb.OpenQuick(t.Context(), path) }},
			{name: "quick write", open: func(path string) (*sql.DB, error) { return cdb.OpenQuickWrite(t.Context(), path) }},
			{name: "read only", open: func(path string) (*sql.DB, error) { return cdb.OpenReadOnly(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				src, path := v1test.File(t, ".", ""), filepath.Join(t.TempDir(), "copy.cdb")
				writer, err := sql.Open("sqlite", src)
				require.NoError(t, err)
				defer writer.Close()
				writer.SetMaxOpenConns(1)
				_, err = writer.Exec("PRAGMA cache_size=1; BEGIN; UPDATE tracks SET title='Interrupted'; UPDATE waveforms SET data=zeroblob(100000)")
				require.NoError(t, err)
				before := map[string][]byte{}
				for _, suffix := range []string{"", "-journal"} {
					before[suffix], err = os.ReadFile(src + suffix)
					require.NoError(t, err)
					require.NotEmpty(t, before[suffix])
					require.NoError(t, os.WriteFile(path+suffix, before[suffix], 0o644))
				}
				_, err = tc.open(path)
				require.ErrorContains(t, err, "can't be read without changing it")
				for suffix, want := range before {
					got, err := os.ReadFile(path + suffix)
					require.NoError(t, err)
					require.Equal(t, want, got, suffix)
				}
			})
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := cdb.Open(ctx, v1test.File(t, ".", ""))
		require.ErrorIs(t, err, context.Canceled)
		require.NotContains(t, err.Error(), "without changing it")
	})

	t.Run("every connection", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), v1test.File(t, ".", ""))
		require.NoError(t, err)
		defer db.Close()
		for range 2 {
			conn, err := db.Conn(t.Context())
			require.NoError(t, err)
			defer conn.Close()
			tracks, err := cdb.New(conn).ListTracks(t.Context())
			require.NoError(t, err)
			require.Len(t, tracks, 2)
		}
	})

	t.Run("reads as current", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), v1test.File(t, ".", ""))
		require.NoError(t, err)
		defer db.Close()
		q := cdb.New(db)
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)

		track := lib.Tracks[0]
		require.Equal(t, int64(12400), *track.Bpm100)
		require.Equal(t, lib.Artists[0].Uuid, *track.ArtistUuid)
		require.Equal(t, lib.Artists[1].Uuid, *track.ComposerUuid)
		require.Equal(t, lib.Albums[0].Uuid, *track.AlbumUuid)
		require.Equal(t, "2026-10-15T23:03:52.000Z", track.AddedAt.Format(cdb.TimeFormat))
		require.Equal(t, "2004-01-01T00:00:00.000Z", track.ReleasedAt.Format(cdb.TimeFormat))
		require.Equal(t, "2026-10-15T00:00:00.000Z", lib.Tracks[1].AddedAt.Format(cdb.TimeFormat))
		require.Nil(t, lib.Tracks[1].ReleasedAt)
		require.Nil(t, lib.Tracks[1].ArtistUuid)
		require.Nil(t, lib.Albums[1].ArtistUuid)

		grid, err := q.GetBeatGrid(t.Context(), analysis)
		require.NoError(t, err)
		beats, err := cdb.DecodeBeats(grid.BeatsJson)
		require.NoError(t, err)
		require.Equal(t, []cdb.Beat{{1, 12400, 2, 2000}, {2, 12400, 486, 486000}}, beats)

		var cues, files, waveforms []string
		for _, c := range lib.Cues {
			cues = append(cues, *c.Kind)
		}
		for _, f := range lib.AnalysisFiles {
			files = append(files, f.Kind)
		}
		for _, w := range lib.Waveforms {
			waveforms = append(waveforms, *w.Kind)
		}
		require.Equal(t, []string{"hot_cue", "memory_cue", "hot_cue"}, cues)
		require.ElementsMatch(t, []string{"grid", "DAT", "EXT", "2EX", "three_band_scales"}, files)
		require.Equal(t, []string{"PWAV", "PWV2", "PWV3", "PWV4", "PWV5", "PWV6", "PWV7"}, waveforms)

		list, err := q.ListPlaylistTrackSummaries(t.Context(), v1test.Playlist)
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.Equal(t, []string{"Artist", "Track", "/Music/Track.aiff"}, []string{*list[0].Artist, *list[0].Title, *list[0].FilePath})

		require.Len(t, lib.Activities, 1)
		require.JSONEq(t, `{"action":"analyze","provider":"deadca7"}`, *lib.Activities[0].OptionsJson)
		require.Equal(t, "[]", lib.Activities[0].SrcJson)
		changes, err := q.ListActivityChanges(t.Context(), lib.Activities[0].Uuid)
		require.NoError(t, err)
		require.Equal(t, lib.ActivityChanges, changes)
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
			want   string
		}{
			{change: "ALTER TABLE tracks DROP COLUMN content_revision", name: "earlier schema", want: "schema shape for tracks"},
			{change: "PRAGMA user_version=2", name: "earlier schema stamped 2", want: "mismatch"},
			{change: "PRAGMA user_version=2; UPDATE goose_db_version SET version_id=2 WHERE version_id=1", name: "earlier version 2", want: "unsupported cdb"},
			{change: "UPDATE analyses SET uuid=NULL", name: "no analysis uuid", want: "analyses requires nonempty keys"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := cdb.Open(t.Context(), v1test.File(t, ".", tc.change))
				require.ErrorContains(t, err, tc.want)
			})
		}
	})

	t.Run("quick write rejects", func(t *testing.T) {
		_, err := cdb.OpenQuickWrite(t.Context(), v1test.File(t, ".", ""))
		require.ErrorContains(t, err, "read-only")
	})

	t.Run("writes reject", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), v1test.File(t, ".", ""))
		require.NoError(t, err)
		defer db.Close()
		for _, tc := range []struct {
			name  string
			write func() error
		}{
			{name: "move playlist track", write: func() error { return cdb.MovePlaylistTrack(t.Context(), db, v1test.Playlist, 0, 0) }},
			{name: "save", write: func() error { return cdb.Save(t.Context(), db, cdb.Library{}) }},
			{name: "set playlist tracks", write: func() error { return cdb.SetPlaylistTracks(t.Context(), db, v1test.Playlist, nil, nil) }},
		} {
			t.Run(tc.name, func(t *testing.T) { require.ErrorContains(t, tc.write(), "cdb schema 1 is read-only") })
		}
	})

	t.Run("migrate rejects", func(t *testing.T) {
		db, err := sql.Open("sqlite", v1test.File(t, ".", ""))
		require.NoError(t, err)
		defer db.Close()
		require.ErrorContains(t, cdb.Migrate(t.Context(), db), "schema 1")
	})
}
