package v2_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

var tables = []string{
	cdb.TableActivities, cdb.TableActivityChanges, cdb.TableAlbums, cdb.TableAnalyses, cdb.TableAnalysisFiles, cdb.TableArtists, cdb.TableArtworkFiles, cdb.TableBeats,
	cdb.TableCatalogFiles, cdb.TableCatalogPlaylistTracks, cdb.TableCatalogPlaylists, cdb.TableCatalogTracks, cdb.TableCatalogs,
	cdb.TableCues, cdb.TablePhrases, cdb.TableTracks, cdb.TableVBRInfo, cdb.TableWaveforms,
}

func baseline(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "baseline.cdb")
	db, err := cdb.Open(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	data, err := os.ReadFile("../testdata/baseline/data.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(data))
	require.NoError(t, err)
	return db, path
}

// ! dump leaves out rowid, which the views of an older minor version select as a column so that queries can
// ! order by it.
func dump(t *testing.T, db *sql.DB, table string) []map[string]any {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table + " ORDER BY rowid")
	require.NoError(t, err)
	defer rows.Close()
	cols, err := rows.Columns()
	require.NoError(t, err)
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		require.NoError(t, rows.Scan(ptrs...))
		row := map[string]any{}
		for i, col := range cols {
			row[col] = values[i]
		}
		delete(row, "rowid")
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	return out
}

func userVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var v int64
	require.NoError(t, db.QueryRow("PRAGMA user_version").Scan(&v))
	return v
}

func TestOpen(t *testing.T) {
	t.Run("new", func(t *testing.T) {
		tests := []struct {
			name string
			open func(t *testing.T) (*sql.DB, error)
		}{
			{name: "file", open: func(t *testing.T) (*sql.DB, error) {
				return cdb.Open(t.Context(), filepath.Join(t.TempDir(), "new.cdb"))
			}},
			{name: "memory", open: func(t *testing.T) (*sql.DB, error) { return cdb.OpenMemory(t.Context()) }},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db, err := tc.open(t)
				require.NoError(t, err)
				defer db.Close()
				require.Equal(t, cdb.Major, userVersion(t, db))
				require.NoError(t, cdb.Validate(t.Context(), db))
			})
		}
	})

	t.Run("baseline", func(t *testing.T) {
		db, path := baseline(t)
		before := map[string][]map[string]any{}
		for _, table := range tables {
			before[table] = dump(t, db, table)
		}
		require.NoError(t, cdb.Migrate(t.Context(), path))
		again, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		require.NoError(t, again.Close())
		for table, rows := range before {
			require.Equal(t, rows, dump(t, db, table), table)
		}
		ro, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		defer ro.Close()
		require.NoError(t, cdb.Validate(t.Context(), ro))
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			change string
			name   string
		}{
			{change: "PRAGMA user_version=0", name: "version 0"},
			{change: "PRAGMA user_version=1", name: "version 1"},
			{change: "PRAGMA user_version=3", name: "version 3"},
			{change: "PRAGMA user_version=999", name: "version 999"},
			{change: "ALTER TABLE tracks DROP COLUMN title", name: "dropped column"},
			{change: "DROP INDEX analyses_track_selected_unique", name: "dropped index"},
			{change: "DROP INDEX waveforms_kind", name: "dropped plain index"},
			{change: "DROP INDEX waveforms_kind; CREATE INDEX waveforms_kind ON waveforms(kind)", name: "changed index"},
			{change: "ALTER TABLE tracks ADD COLUMN later TEXT NOT NULL DEFAULT ''; ALTER TABLE tracks DROP COLUMN genre", name: "added and dropped column"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE analyses SET uuid='' WHERE uuid='00000000-0000-7000-8000-000000001002'", name: "empty key"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE catalog_playlists SET parent_uuid='00000000-0000-7000-8000-00000000f002' WHERE uuid='00000000-0000-7000-8000-00000000f001'", name: "playlist cycle"},
			{change: "PRAGMA foreign_keys=OFF; UPDATE catalog_playlists SET kind='folder' WHERE uuid='00000000-0000-7000-8000-00000000f002'", name: "folder entries"},
			{change: "DELETE FROM catalogs WHERE kind='main'", name: "no main catalog"},
			{change: "UPDATE cues SET cue_index=''", name: "empty child index"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				db, path := baseline(t)
				_, err := db.Exec(tc.change)
				require.NoError(t, err)
				before, err := os.ReadFile(path)
				require.NoError(t, err)
				rw, err := cdb.Open(t.Context(), path)
				require.Error(t, err)
				require.Nil(t, rw)
				ro, err := cdb.OpenReadOnly(t.Context(), path)
				require.Error(t, err)
				require.Nil(t, ro)
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	})
}

func TestBeats(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		tests := []struct {
			beats []cdb.Beat
			json  string
			name  string
		}{
			{beats: []cdb.Beat{}, json: "[]", name: "empty"},
			{beats: []cdb.Beat{{1, 12800, 0, 0}, {2, 12800, 468, 468750}}, json: "[[1,12800,0,0],[2,12800,468,468750]]", name: "two"},
			{beats: []cdb.Beat{{3, 12800, 937, 938100}}, json: "[[3,12800,937,938100]]", name: "fraction past a millisecond"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, err := cdb.EncodeBeats(tc.beats)
				require.NoError(t, err)
				require.Equal(t, tc.json, got)
				beats, err := cdb.DecodeBeats(got)
				require.NoError(t, err)
				require.Equal(t, tc.beats, beats)
			})
		}
	})

	t.Run("rejects", func(t *testing.T) {
		tests := []struct {
			json string
			name string
		}{
			{json: "", name: "empty"},
			{json: "null", name: "null"},
			{json: "{}", name: "object"},
			{json: "[[1,12800,0]]", name: "short"},
			{json: "[[1,12800,0,0,4]]", name: "long"},
			{json: "[[1,128.5,0,0]]", name: "float"},
			{json: "[[1,12800,469,468750]]", name: "negative fraction"},
			{json: "[[1,12800,469,534536]]", name: "fraction overflow"},
			{json: "[[0,12800,0,0]]", name: "beat number 0"},
			{json: "[[5,12800,0,0]]", name: "beat number 5"},
			{json: "[[1,65536,0,0]]", name: "bpm overflow"},
			{json: "[[1,12800,-1,-1000]]", name: "negative time"},
			{json: "[[1,12800,9223372036854775,9223372036854775807]]", name: "time overflow"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := cdb.DecodeBeats(tc.json)
				require.Error(t, err)
			})
		}
	})

	t.Run("encode rejects", func(t *testing.T) {
		_, err := cdb.EncodeBeats([]cdb.Beat{{1, 12800, 469, 468750}})
		require.Error(t, err)
	})

	t.Run("baseline", func(t *testing.T) {
		db, _ := baseline(t)
		var value string
		require.NoError(t, db.QueryRow("SELECT beats_json FROM beats WHERE analysis_uuid='00000000-0000-7000-8000-000000001001'").Scan(&value))
		beats, err := cdb.DecodeBeats(value)
		require.NoError(t, err)
		require.Equal(t, []cdb.Beat{{1, 12345, 0, 0}, {2, 12345, 486, 487026}}, beats)
	})
}

func TestTime(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		tests := []struct {
			json string
			name string
			ok   bool
		}{
			{json: `"2026-11-29T12:00:00.000Z"`, name: "timestamp", ok: true},
			{json: `null`, name: "null", ok: true},
			{json: `1`, name: "number"},
			{json: `"2026-11-29"`, name: "date"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				var v cdb.Time
				err := json.Unmarshal([]byte(tc.json), &v)
				if tc.ok {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
				}
			})
		}
	})
}

func TestKeys(t *testing.T) {
	t.Run("from name", func(t *testing.T) {
		tests := []struct {
			name string
			want string
		}{
			{name: "Dm", want: "7A"},
			{name: "F#m", want: "11A"},
			{name: "Bb", want: "6B"},
			{name: "8A", want: "8A"},
			{name: "12b", want: "12B"},
			{name: "Amin", want: "8A"},
			{name: "Cmaj", want: "8B"},
			{name: "G#min", want: "1A"},
			{name: "A#maj", want: "6B"},
			{name: "am", want: "8A"},
			{name: "Am", want: "8A"},
			{name: "C#m", want: "12A"},
			{name: "Dbmaj", want: "3B"},
			{name: "bbm", want: "3A"},
			{name: "B", want: "1B"},
			{name: "Gb", want: "2B"},
			{name: "E minor", want: "9A"},
			{name: "F major", want: "7B"},
			{name: "Cb", want: "1B"},
			{name: "CM", want: "8B"},
			{name: "Cm", want: "5A"},
			{name: "c#min", want: "12A"},
			{name: "dMAJOR", want: "10B"},
			{name: "B#m", want: "5A"},
			{name: "F\u266fm", want: "11A"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := cdb.KeyFromName(tc.name)
				require.True(t, ok)
				require.Equal(t, tc.want, got)
			})
		}
	})
	t.Run("not a key", func(t *testing.T) {
		for _, name := range []string{"H", "Am7", "Cmajor7", "13A", "#m", "d", "ab", "a", "bb", "c#", "e minor7", "Mm"} {
			t.Run(name, func(t *testing.T) {
				_, ok := cdb.KeyFromName(name)
				require.False(t, ok)
			})
		}
	})
}

func TestTotals(t *testing.T) {
	db, err := cdb.OpenMemory(t.Context())
	require.NoError(t, err)
	defer db.Close()
	insert := func(track, trackCount, disc, discCount any) (string, error) {
		id := cdb.NewUUID()
		_, err := db.Exec("INSERT INTO tracks (uuid, track_number, track_count, disc_number, disc_count) VALUES (?, ?, ?, ?, ?)", id, track, trackCount, disc, discCount)
		return id, err
	}

	t.Run("not positive", func(t *testing.T) {
		tests := []struct {
			discs, tracks any
			name          string
		}{
			{name: "zero tracks", tracks: 0},
			{name: "negative tracks", tracks: -1},
			{discs: 0, name: "zero discs"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				_, err := insert(1, tc.tracks, 1, tc.discs)
				require.ErrorContains(t, err, "CHECK constraint failed")
			})
		}
	})

	t.Run("below the number", func(t *testing.T) {
		_, err := insert(3, 12, 1, 2)
		require.NoError(t, err)
		_, err = insert(nil, 12, nil, 2)
		require.NoError(t, err)
		tracks, err := insert(9, 4, 1, 1)
		require.NoError(t, err)
		discs, err := insert(1, 1, 2, 1)
		require.NoError(t, err)
		observation := cdb.NewUUID()
		_, err = db.Exec("INSERT INTO catalog_tracks (uuid, catalog_uuid, track_uuid, provider, track_number, track_count) SELECT ?, uuid, ?, 'test', 2, 1 FROM catalogs WHERE kind='main'", observation, discs)
		require.NoError(t, err)
		require.NoError(t, cdb.Validate(t.Context(), db), "kept as the source has it")
		got, err := cdb.ImplausibleTotals(t.Context(), db)
		require.NoError(t, err)
		require.Equal(t, []cdb.ImplausibleTotal{
			{Column: "track_count", Table: cdb.TableCatalogTracks, Uuid: observation},
			{Column: "disc_count", Table: cdb.TableTracks, Uuid: discs},
			{Column: "track_count", Table: cdb.TableTracks, Uuid: tracks},
		}, got)
	})
}

func TestNewUUID(t *testing.T) {
	t.Run("v7", func(t *testing.T) {
		id, err := uuid.Parse(cdb.NewUUID())
		require.NoError(t, err)
		require.Equal(t, byte(7), id[6]>>4)
	})

	t.Run("main catalog", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		var s string
		require.NoError(t, db.QueryRow("SELECT uuid FROM catalogs WHERE kind='main'").Scan(&s))
		require.Equal(t, strings.ToLower(s), s)
		id, err := uuid.Parse(s)
		require.NoError(t, err)
		require.Equal(t, byte(7), id[6]>>4)
		require.Equal(t, byte(2), id[8]>>6)
	})
}

func TestQueries(t *testing.T) {
	const analysis, playlist = "00000000-0000-7000-8000-000000001001", "00000000-0000-7000-8000-00000000f002"
	db, path := baseline(t)
	q := cdb.New(db)

	t.Run("summaries", func(t *testing.T) {
		all, err := q.ListTrackSummaries(t.Context())
		require.NoError(t, err)
		require.Len(t, all, 3)
		list, err := q.ListPlaylistTrackSummaries(t.Context(), playlist)
		require.NoError(t, err)
		require.Len(t, list, 3)
		for i, r := range list {
			require.Equal(t, []any{*all[i].Position, all[i].CatalogTrackUuid, playlist}, []any{r.Position, r.CatalogTrackUuid, *all[i].PlaylistUuid})
			require.Equal(t, []any{"Track", "Artist", analysis}, []any{*r.Title, *r.Artist, *r.AnalysisUuid})
		}
		one, err := q.GetTrackSummaryByPath(t.Context(), cdb.GetTrackSummaryByPathParams{CatalogUuid: all[0].CatalogUuid, FilePath: new("/Contents/original.mp3")})
		require.NoError(t, err)
		require.Equal(t, []any{list[0].CatalogTrackUuid, int64(307)}, []any{one.CatalogTrackUuid, *one.PhraseEndBeat})
	})

	t.Run("one analysis", func(t *testing.T) {
		lib, err := cdb.Load(t.Context(), db)
		require.NoError(t, err)
		again := lib.Waveforms[0]
		again.WaveformID = 99
		require.NoError(t, q.InsertWaveform(t.Context(), cdb.InsertWaveformParams(again)))
		w, err := q.GetWaveform(t.Context(), cdb.GetWaveformParams{AnalysisUuid: analysis, Kind: lib.Waveforms[0].Kind})
		require.NoError(t, err)
		require.Equal(t, lib.Waveforms[0], w)
		overviews, err := q.ListSelectedWaveforms(t.Context(), lib.Waveforms[0].Kind)
		require.NoError(t, err)
		require.Len(t, overviews, 1)
		require.Equal(t, w.Data, overviews[0].Data)
		grid, err := q.GetBeatGrid(t.Context(), analysis)
		require.NoError(t, err)
		require.Equal(t, lib.BeatGrids[0], grid)
		cues, err := q.ListAnalysisCues(t.Context(), analysis)
		require.NoError(t, err)
		require.Equal(t, lib.Cues, cues)
		phrases, err := q.ListAnalysisPhrases(t.Context(), analysis)
		require.NoError(t, err)
		require.Equal(t, lib.Phrases, phrases)
	})

	t.Run("quick write", func(t *testing.T) {
		db, path := baseline(t)
		quick, err := cdb.OpenQuickWrite(t.Context(), path)
		require.NoError(t, err)
		defer quick.Close()
		tx, err := quick.BeginTx(t.Context(), nil)
		require.NoError(t, err)
		_, err = db.Exec("PRAGMA busy_timeout=0; DELETE FROM cues")
		require.ErrorContains(t, err, "locked")
		_, err = tx.Exec("DELETE FROM cues")
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		require.NoError(t, cdb.Validate(t.Context(), db))
	})

	t.Run("quick write creates nothing", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.cdb")
		_, err := cdb.OpenQuickWrite(t.Context(), missing)
		require.Error(t, err)
		require.NoFileExists(t, missing)
	})

	t.Run("quick open", func(t *testing.T) {
		quick, err := cdb.OpenQuick(t.Context(), path)
		require.NoError(t, err)
		defer quick.Close()
		_, err = quick.Exec("DELETE FROM cues")
		require.ErrorContains(t, err, "readonly")
		_, err = db.Exec("ALTER TABLE catalog_playlists DROP COLUMN file_path")
		require.NoError(t, err)
		_, err = cdb.OpenQuick(t.Context(), path)
		require.ErrorContains(t, err, "schema shape for catalog_playlists")
		_, err = db.Exec("PRAGMA user_version=3")
		require.NoError(t, err)
		_, err = cdb.OpenQuick(t.Context(), path)
		require.ErrorContains(t, err, "version 3, not 2")
	})

	t.Run("undo an activity", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		q := cdb.New(db)
		now := cdb.Now()
		for _, id := range []string{"a", "b"} {
			require.NoError(t, q.InsertActivity(t.Context(), cdb.InsertActivityParams{AppliedAt: &now, CreatedAt: now, DestJson: "{}", Operation: "update", SrcJson: "[]", Status: "applied", SummaryJson: "{}", Uuid: id}))
		}
		require.NoError(t, q.SetActivityStatus(t.Context(), cdb.SetActivityStatusParams{Status: "undone", UndoneAt: &now, Uuid: "b"}))
		got, err := q.ListActivities(t.Context())
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Equal(t, "applied", got[0].Status)
		require.Nil(t, got[0].UndoneAt)
		require.Equal(t, "undone", got[1].Status)
		require.Equal(t, now, *got[1].UndoneAt)
		require.Error(t, q.SetActivityStatus(t.Context(), cdb.SetActivityStatusParams{Status: "unknown", Uuid: "a"}))
	})
}

// ! notes lists a column that this version doesn't know, in playlist order, with -1 for null.
func notes(t *testing.T, db *sql.DB, playlist string) []int64 {
	t.Helper()
	rows, err := db.Query("SELECT coalesce(note, -1) FROM catalog_playlist_tracks WHERE playlist_uuid = ? ORDER BY position", playlist)
	require.NoError(t, err)
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var note int64
		require.NoError(t, rows.Scan(&note))
		out = append(out, note)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestSetPlaylistTracks(t *testing.T) {
	const (
		playlist = "00000000-0000-7000-8000-00000000f002"
		a        = "00000000-0000-7000-8000-00000000e001"
		b        = "00000000-0000-7000-8000-00000000e002"
	)
	now := []string{a, b, a}
	tracks := func(t *testing.T, db *sql.DB) []string {
		t.Helper()
		require.NoError(t, cdb.Validate(t.Context(), db))
		rows, err := cdb.New(db).ListPlaylistTracks(t.Context(), playlist)
		require.NoError(t, err)
		var got []string
		for _, r := range rows {
			got = append(got, r.CatalogTrackUuid)
		}
		return got
	}

	t.Run("saved", func(t *testing.T) {
		for _, tc := range []struct {
			after []string
			name  string
		}{
			{after: []string{b, a, a}, name: "reorder"},
			{after: []string{a, b, a, b}, name: "add"},
			{after: []string{b}, name: "remove"},
			{name: "empty"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, _ := baseline(t)
				require.NoError(t, cdb.SetPlaylistTracks(t.Context(), db, playlist, now, tc.after))
				require.Equal(t, tc.after, tracks(t, db))
			})
		}
	})

	t.Run("keeps newer columns", func(t *testing.T) {
		db, path := baseline(t)
		change(t, path, "ALTER TABLE catalog_playlist_tracks ADD COLUMN note INTEGER; UPDATE catalog_playlist_tracks SET note = position")
		require.NoError(t, cdb.SetPlaylistTracks(t.Context(), db, playlist, now, []string{b, a, b, a}))
		require.Equal(t, []int64{1, 0, -1, 2}, notes(t, db, playlist))
	})

	t.Run("changed since", func(t *testing.T) {
		db, _ := baseline(t)
		require.ErrorIs(t, cdb.SetPlaylistTracks(t.Context(), db, playlist, []string{a, b}, []string{b}), cdb.ErrPlaylistChanged)
		require.Equal(t, now, tracks(t, db))
	})

	t.Run("playlist gone", func(t *testing.T) {
		db, _ := baseline(t)
		require.ErrorIs(t, cdb.SetPlaylistTracks(t.Context(), db, "gone", nil, nil), cdb.ErrPlaylistChanged)
	})

	t.Run("can't hold tracks", func(t *testing.T) {
		for _, tc := range []struct{ kind, name, want string }{
			{kind: "folder", name: "folder", want: "cannot contain track entries"},
			{kind: "playlist", name: "playlist with a child", want: "requires a folder parent"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, _ := baseline(t)
				q := cdb.New(db)
				node, err := q.GetCatalogPlaylist(t.Context(), playlist)
				require.NoError(t, err)
				parent := cdb.NewUUID()
				require.NoError(t, q.InsertCatalogPlaylist(t.Context(), cdb.InsertCatalogPlaylistParams{CatalogUuid: node.CatalogUuid, Kind: tc.kind, Name: "Parent", Uuid: parent}))
				require.NoError(t, q.InsertCatalogPlaylist(t.Context(), cdb.InsertCatalogPlaylistParams{CatalogUuid: node.CatalogUuid, Kind: "playlist", Name: "Child", ParentUuid: &parent, Uuid: cdb.NewUUID()}))
				require.ErrorContains(t, cdb.SetPlaylistTracks(t.Context(), db, parent, nil, []string{a}), tc.want)
				require.NoError(t, cdb.Validate(t.Context(), db))
			})
		}
	})

	t.Run("unknown track", func(t *testing.T) {
		db, _ := baseline(t)
		err := cdb.SetPlaylistTracks(t.Context(), db, playlist, now, []string{b, "nope"})
		require.Error(t, err)
		require.NotErrorIs(t, err, cdb.ErrPlaylistChanged)
		require.Equal(t, now, tracks(t, db))
	})
}

func TestMovePlaylistTrack(t *testing.T) {
	const playlist = "00000000-0000-7000-8000-00000000f002"
	t.Run("order", func(t *testing.T) {
		for _, tc := range []struct {
			from, to int64
			name     string
			want     []string
		}{
			{from: 0, name: "down", to: 1, want: []string{"e002", "e001", "e001"}},
			{from: 2, name: "up", to: 0, want: []string{"e001", "e001", "e002"}},
			{from: 1, name: "same", to: 1, want: []string{"e001", "e002", "e001"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, _ := baseline(t)
				require.NoError(t, cdb.MovePlaylistTrack(t.Context(), db, playlist, tc.from, tc.to))
				rows, err := cdb.New(db).ListPlaylistTracks(t.Context(), playlist)
				require.NoError(t, err)
				var got []string
				for i, r := range rows {
					require.Equal(t, int64(i), r.Position)
					got = append(got, r.CatalogTrackUuid[len(r.CatalogTrackUuid)-4:])
				}
				require.Equal(t, tc.want, got)
				require.NoError(t, cdb.Validate(t.Context(), db))
			})
		}
	})

	t.Run("keeps newer columns", func(t *testing.T) {
		db, path := baseline(t)
		change(t, path, "ALTER TABLE catalog_playlist_tracks ADD COLUMN note INTEGER; UPDATE catalog_playlist_tracks SET note = position")
		require.NoError(t, cdb.MovePlaylistTrack(t.Context(), db, playlist, 2, 0))
		require.Equal(t, []int64{2, 0, 1}, notes(t, db, playlist))
	})

	t.Run("no such entry", func(t *testing.T) {
		db, _ := baseline(t)
		require.Error(t, cdb.MovePlaylistTrack(t.Context(), db, playlist, 0, 9))
	})
}
