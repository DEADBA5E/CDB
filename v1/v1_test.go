package v1_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/DEADBA5E/CDB/internal/v1test"
	v1 "github.com/DEADBA5E/CDB/v1"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestV1(t *testing.T) {
	t.Run("shape", func(t *testing.T) {
		const path = "shape.json"
		db, err := sql.Open("sqlite", v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		shape, err := cdbfile.ReadShape(t.Context(), db)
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
		require.True(t, string(want) == string(got), "%s is stale; run go test ./v1 -run TestV1/shape -update", path)
	})

	t.Run("opens unchanged", func(t *testing.T) {
		tests := []struct {
			name string
			open func(path string) (*sql.DB, error)
		}{
			{name: "open", open: func(path string) (*sql.DB, error) { return v1.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return v1.OpenQuick(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := v1test.File(t, "..", "")
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				db, err := tc.open(path)
				require.NoError(t, err)
				defer db.Close()
				_, err = db.Exec("DELETE FROM tracks")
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
			{name: "open", open: func(path string) (*sql.DB, error) { return v1.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return v1.OpenQuick(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				src, path := v1test.File(t, "..", ""), filepath.Join(t.TempDir(), "copy.cdb")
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
				tracks, err := v1.New(db).ListTracks(t.Context())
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
			{name: "open", open: func(path string) (*sql.DB, error) { return v1.Open(t.Context(), path) }},
			{name: "quick", open: func(path string) (*sql.DB, error) { return v1.OpenQuick(t.Context(), path) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				src, path := v1test.File(t, "..", ""), filepath.Join(t.TempDir(), "copy.cdb")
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
		_, err := v1.Open(ctx, v1test.File(t, "..", ""))
		require.ErrorIs(t, err, context.Canceled)
		require.NotContains(t, err.Error(), "without changing it")
	})

	t.Run("queries", func(t *testing.T) {
		db, err := v1.Open(t.Context(), v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		q := v1.New(db)
		tracks, err := q.ListTracks(t.Context())
		require.NoError(t, err)
		require.Len(t, tracks, 2)
		require.Equal(t, []any{"Track", int64(12400), int64(26)}, []any{*tracks[0].Title, *tracks[0].Tempo, *tracks[0].ComposerID})
		analyses, err := q.ListAnalyses(t.Context())
		require.NoError(t, err)
		require.Len(t, analyses, 1)
		waveforms, err := q.ListAnalysisWaveforms(t.Context(), &analyses[0].ID)
		require.NoError(t, err)
		require.Len(t, waveforms, 8)
		grid, err := q.GetBeatGrid(t.Context(), analyses[0].ID)
		require.NoError(t, err)
		require.Equal(t, "[[1,12400,2],[2,12400,486]]", grid.BeatsJson)
		entries, err := q.ListPlaylistTracks(t.Context(), v1test.Playlist)
		require.NoError(t, err)
		require.Len(t, entries, 1)
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
			want   string
		}{
			{change: "ALTER TABLE tracks DROP COLUMN content_revision", name: "earlier schema", want: "schema shape for tracks"},
			{change: "PRAGMA user_version=2", name: "version 2", want: "cdb version 2, not 1"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := v1.Open(t.Context(), v1test.File(t, "..", tc.change))
				require.ErrorContains(t, err, tc.want)
			})
		}
	})
}
