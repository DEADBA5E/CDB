package cdb_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/stretchr/testify/require"
)

func v1File(t *testing.T, change string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v1.cdb")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY, version_id INTEGER NOT NULL, is_applied INTEGER NOT NULL); INSERT INTO goose_db_version(version_id, is_applied) VALUES (0, 1), (1, 1); PRAGMA user_version=1")
	require.NoError(t, err)
	for _, name := range []string{"v1/schema.sql", "testdata/v1/data.sql"} {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, name)
	}
	_, err = db.Exec(change)
	require.NoError(t, err)
	return path
}

func TestV1(t *testing.T) {
	const (
		analysis = "00000000-0000-7000-8000-000000001001"
		playlist = "00000000-0000-7000-8000-00000000f001"
	)

	t.Run("shape", func(t *testing.T) {
		const path = "v1/shape.json"
		db, err := sql.Open("sqlite", v1File(t, ""))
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
				path := v1File(t, "")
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

	t.Run("every connection", func(t *testing.T) {
		db, err := cdb.Open(t.Context(), v1File(t, ""))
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
		db, err := cdb.Open(t.Context(), v1File(t, ""))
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
		require.ElementsMatch(t, []string{"grid", "three_band_scales"}, files)
		require.Equal(t, []string{"PWAV", "PWV2", "PWV3", "PWV4", "PWV5", "PWV6", "PWV7"}, waveforms)

		list, err := q.ListPlaylistTrackSummaries(t.Context(), playlist)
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
				_, err := cdb.Open(t.Context(), v1File(t, tc.change))
				require.ErrorContains(t, err, tc.want)
			})
		}
	})

	t.Run("quick write rejects", func(t *testing.T) {
		_, err := cdb.OpenQuickWrite(t.Context(), v1File(t, ""))
		require.ErrorContains(t, err, "read-only")
	})

	t.Run("migrate rejects", func(t *testing.T) {
		db, err := sql.Open("sqlite", v1File(t, ""))
		require.NoError(t, err)
		defer db.Close()
		require.ErrorContains(t, cdb.Migrate(t.Context(), db), "schema 1")
	})
}
