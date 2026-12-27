package cdb_test

import (
	"context"
	"database/sql"
	"flag"
	"os"
	"path/filepath"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/v1test"
	v1 "github.com/DEADBA5E/CDB/v1"
	v2 "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

const samples = "testdata/samples"

var update = flag.Bool("update", false, "add the samples that are missing")

// ! addSamples makes the version 1 sample and one of the latest version. A sample that exists stays as the
// ! release that made it left it.
func addSamples(t *testing.T) {
	t.Helper()
	minor, err := v2.Minor()
	require.NoError(t, err)
	latest := filepath.Join(samples, "v"+cdb.Version{Major: v2.Major, Minor: minor}.String()+".cdb")
	if _, err := os.Stat(latest); err != nil {
		db, err := v2.Open(t.Context(), latest)
		require.NoError(t, err)
		data, err := os.ReadFile("testdata/baseline/data.sql")
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err)
		w := v2.PackWaveform(v2.Waveform{AnalysisUuid: sampleAnalysis, Data: sampleEntries(), EntryBytes: new(int64(3)), EntryCount: new(int64(400)), Kind: new("PWV6"), WaveformID: 1})
		require.NoError(t, v2.New(db).InsertWaveform(t.Context(), v2.InsertWaveformParams(w)))
		require.NoError(t, db.Close())
	}
	if one := filepath.Join(samples, "v1.cdb"); !exists(one) {
		data, err := os.ReadFile(v1test.File(t, ".", ""))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(one, data, 0o644))
	}
}

const sampleAnalysis = "00000000-0000-7000-8000-000000001001"

// ! sampleEntries is the PWV6 waveform that samples of version 2.3 and later hold packed.
func sampleEntries() []byte {
	out := make([]byte, 3*400)
	for i := range out {
		out[i] = byte(i*7%251 + i/3%5)
	}
	return out
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func trackTitles(ctx context.Context, path string, major int64) (titles []string, err error) {
	open := v2.OpenReadOnly
	if major == v1.Major {
		open = v1.Open
	}
	db, err := open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if major == v1.Major {
		tracks, err := v1.New(db).ListTracks(ctx)
		for _, track := range tracks {
			titles = append(titles, *track.Title)
		}
		return titles, err
	}
	tracks, err := v2.New(db).ListTracks(ctx)
	for _, track := range tracks {
		titles = append(titles, *track.Title)
	}
	return titles, err
}

func TestSamples(t *testing.T) {
	if *update {
		addSamples(t)
	}
	t.Run("latest version", func(t *testing.T) {
		minor, err := v2.Minor()
		require.NoError(t, err)
		require.FileExists(t, filepath.Join(samples, "v"+cdb.Version{Major: v2.Major, Minor: minor}.String()+".cdb"))
	})

	t.Run("packed waveform", func(t *testing.T) {
		tests := []struct{ name string }{{name: "v2.3.cdb"}}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db, err := v2.OpenReadOnly(t.Context(), filepath.Join(samples, tc.name))
				require.NoError(t, err)
				defer db.Close()
				w, err := v2.New(db).GetWaveform(t.Context(), v2.GetWaveformParams{AnalysisUuid: sampleAnalysis, Kind: new("PWV6")})
				require.NoError(t, err)
				require.Nil(t, w.Data)
				require.NotNil(t, w.DataPacked)
				data, err := v2.WaveformData(w)
				require.NoError(t, err)
				require.Equal(t, sampleEntries(), data)
			})
		}
	})

	t.Run("open", func(t *testing.T) {
		tests := []struct {
			name    string
			version cdb.Version
		}{
			{name: "v1.cdb", version: cdb.Version{Major: 1}},
			{name: "v2.0.cdb", version: cdb.Version{Major: 2}},
			{name: "v2.1.cdb", version: cdb.Version{Major: 2, Minor: 1}},
			{name: "v2.2.cdb", version: cdb.Version{Major: 2, Minor: 2}},
			{name: "v2.3.cdb", version: cdb.Version{Major: 2, Minor: 3}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(samples, tc.name)
				require.FileExists(t, path, "run go test . -run TestSamples -update")
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				got, err := cdb.FileVersion(t.Context(), path)
				require.NoError(t, err)
				require.Equal(t, tc.version, got)
				titles, err := trackTitles(t.Context(), path, got.Major)
				require.NoError(t, err)
				require.Contains(t, titles, "Track")
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})
}

func TestFileVersion(t *testing.T) {
	t.Run("unknown major version", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "new.cdb")
		db, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		_, err = db.Exec("PRAGMA user_version=3; CREATE TABLE schema_versions (minor INTEGER); INSERT INTO schema_versions VALUES (1), (4)")
		require.NoError(t, err)
		require.NoError(t, db.Close())
		got, err := cdb.FileVersion(t.Context(), path)
		require.NoError(t, err)
		require.Equal(t, "3.4", got.String())
	})

	t.Run("rejects", func(t *testing.T) {
		dir := t.TempDir()
		empty, text := filepath.Join(dir, "empty.cdb"), filepath.Join(dir, "text.cdb")
		require.NoError(t, os.WriteFile(empty, nil, 0o644))
		require.NoError(t, os.WriteFile(text, []byte("not a database, but long enough to look at"), 0o644))
		for _, path := range []string{empty, text, filepath.Join(dir, "missing.cdb")} {
			_, err := cdb.FileVersion(t.Context(), path)
			require.ErrorContains(t, err, path)
		}
	})
}
