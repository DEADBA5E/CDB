package v2_test

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/DEADBA5E/CDB/internal/v1test"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/stretchr/testify/require"
)

const nextMigration = `ALTER TABLE tracks ADD COLUMN mood TEXT;
ALTER TABLE tracks ADD COLUMN plays INTEGER NOT NULL DEFAULT 3;
CREATE TABLE notes (uuid TEXT NOT NULL PRIMARY KEY);
INSERT INTO schema_versions (applied_at, minor) VALUES (strftime('%Y-%m-%dT%H:%M:%fZ'), 4);`

// ! released copies the version 2.0 sample, which CDB 0.6 wrote.
func released(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../testdata/samples/v2.0.cdb")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "main.cdb")
	require.NoError(t, os.WriteFile(path, data, 0o644))
	return path
}

func bytesOf(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func change(t *testing.T, path, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(statement)
	require.NoError(t, err)
}

// ! withNext adds a made-up next minor version to the real migrations.
func withNext(t *testing.T, statements string) {
	t.Helper()
	files := fstest.MapFS{"migrations/04_next.sql": {Data: []byte(statements)}}
	names, err := fs.Glob(os.DirFS("."), "migrations/*.sql")
	require.NoError(t, err)
	require.Len(t, names, 4, "renumber the next migration")
	for _, name := range names {
		files[name] = &fstest.MapFile{Data: bytesOf(t, name)}
	}
	cdb.SetMigrations(t, files)
}

func TestMigrate(t *testing.T) {
	t.Run("released file", func(t *testing.T) {
		path := released(t)
		before := map[string][]map[string]any{}
		ro, err := cdb.OpenReadOnly(t.Context(), path)
		require.NoError(t, err)
		for _, table := range tables {
			before[table] = dump(t, ro, table)
			require.NotEmpty(t, before[table], table)
		}
		require.NoError(t, ro.Close())
		require.NoError(t, cdb.Migrate(t.Context(), path))
		db, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		defer db.Close()
		for _, table := range tables {
			require.Equal(t, before[table], dump(t, db, table), table)
		}
		once := bytesOf(t, path)
		require.NoError(t, cdb.Migrate(t.Context(), path))
		require.Equal(t, once, bytesOf(t, path))
	})

	t.Run("open doesn't migrate", func(t *testing.T) {
		for name, open := range map[string]func(context.Context, string) (*sql.DB, error){"open": cdb.Open, "quick write": cdb.OpenQuickWrite} {
			t.Run(name, func(t *testing.T) {
				path := released(t)
				before := bytesOf(t, path)
				_, err := open(t.Context(), path)
				require.ErrorIs(t, err, cdb.ErrNeedsMigration)
				require.Equal(t, before, bytesOf(t, path))
			})
		}
	})

	t.Run("older file reads as the latest", func(t *testing.T) {
		db, path := baseline(t)
		require.NoError(t, db.Close())
		withNext(t, nextMigration)
		before := bytesOf(t, path)
		for name, open := range map[string]func(context.Context, string) (*sql.DB, error){"quick": cdb.OpenQuick, "read-only": cdb.OpenReadOnly} {
			t.Run(name, func(t *testing.T) {
				db, err := open(t.Context(), path)
				require.NoError(t, err)
				defer db.Close()
				var title string
				var mood *string
				var plays int
				require.NoError(t, db.QueryRow("SELECT title, mood, plays FROM tracks").Scan(&title, &mood, &plays))
				require.Equal(t, "Track", title)
				require.Equal(t, 3, plays)
				require.Nil(t, mood)
				var notes int
				require.NoError(t, db.QueryRow("SELECT count(*) FROM notes").Scan(&notes))
				require.Zero(t, notes)
				require.ErrorIs(t, cdb.CheckWritable(t.Context(), db), cdb.ErrNeedsMigration)
				require.Equal(t, before, bytesOf(t, path))
			})
		}
	})

	t.Run("newer minor version", func(t *testing.T) {
		db, path := baseline(t)
		require.NoError(t, db.Close())
		change(t, path, nextMigration+"UPDATE tracks SET mood = 'dark'")
		before := bytesOf(t, path)
		require.NoError(t, cdb.Migrate(t.Context(), path))
		require.Equal(t, before, bytesOf(t, path))
		db, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		defer db.Close()
		q := cdb.New(db)
		tracks, err := q.ListTracks(t.Context())
		require.NoError(t, err)
		track := cdb.UpsertTrackParams(tracks[0])
		track.Title = new("Edited")
		require.NoError(t, q.UpsertTrack(t.Context(), track))
		var title, mood string
		require.NoError(t, db.QueryRow("SELECT title, mood FROM tracks").Scan(&title, &mood))
		require.Equal(t, []string{"Edited", "dark"}, []string{title, mood})
	})

	t.Run("failure changes nothing", func(t *testing.T) {
		for _, tc := range []struct{ change, name, next string }{
			{change: "DELETE FROM catalogs WHERE kind='main'", name: "invalid file"},
			{name: "broken migration", next: "ALTER TABLE tracks ADD COLUMN mood TEXT; SELECT nope;"},
			{name: "migration without its version", next: "ALTER TABLE tracks ADD COLUMN mood TEXT;"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				path := released(t)
				change(t, path, tc.change)
				if tc.next != "" {
					withNext(t, tc.next)
				}
				before := bytesOf(t, path)
				require.Error(t, cdb.Migrate(t.Context(), path))
				require.Equal(t, before, bytesOf(t, path))
			})
		}
	})

	t.Run("out of order", func(t *testing.T) {
		names, err := fs.Glob(os.DirFS("."), "migrations/*.sql")
		require.NoError(t, err)
		for minor, name := range names[2:] {
			path := filepath.Join(t.TempDir(), "main.cdb")
			require.NoError(t, os.WriteFile(path, bytesOf(t, fmt.Sprintf("../testdata/samples/v2.%d.cdb", minor)), 0o644))
			before := bytesOf(t, path)
			db, err := sql.Open("sqlite", path)
			require.NoError(t, err)
			_, err = db.Exec("BEGIN; " + string(bytesOf(t, name)))
			require.Error(t, err, name)
			_, _ = db.Exec("ROLLBACK")
			require.NoError(t, db.Close())
			require.Equal(t, before, bytesOf(t, path), name)
		}
	})

	t.Run("incomplete versions", func(t *testing.T) {
		for _, tc := range []struct{ change, name, want string }{
			{change: "DELETE FROM schema_versions WHERE minor > 1; UPDATE schema_versions SET minor = -5", name: "negative", want: "minor version -5"},
			{change: "INSERT INTO schema_versions (applied_at, minor) VALUES ('', -1), ('', 99)", name: "negative in a gap", want: "minor version 99"},
			{change: "INSERT INTO schema_versions (applied_at, minor) VALUES ('', 99)", name: "skipped", want: "minor version 99"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, path := baseline(t)
				require.NoError(t, db.Close())
				change(t, path, tc.change)
				before := bytesOf(t, path)
				require.ErrorContains(t, cdb.Migrate(t.Context(), path), tc.want)
				_, err := cdb.OpenQuick(t.Context(), path)
				require.ErrorContains(t, err, tc.want)
				require.Equal(t, before, bytesOf(t, path))
			})
		}
	})

	t.Run("expression index", func(t *testing.T) {
		db, path := baseline(t)
		require.NoError(t, db.Close())
		change(t, path, "CREATE INDEX tracks_lower ON tracks(lower(title), uuid); CREATE INDEX tracks_upper ON tracks(upper(title))")
		db, err := cdb.Open(t.Context(), path)
		require.NoError(t, err)
		require.NoError(t, db.Close())
	})

	t.Run("made by another program first", func(t *testing.T) {
		path := released(t)
		before := bytesOf(t, path)
		db, err := sql.Open("sqlite", path)
		require.NoError(t, err)
		defer db.Close()
		made, err := cdb.Create(t.Context(), db)
		require.NoError(t, err)
		require.False(t, made)
		require.Equal(t, before, bytesOf(t, path))
	})

	t.Run("other files", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing.cdb")
		require.Error(t, cdb.Migrate(t.Context(), missing))
		require.NoFileExists(t, missing)
		empty := filepath.Join(dir, "empty.cdb")
		require.NoError(t, os.WriteFile(empty, nil, 0o644))
		require.ErrorIs(t, cdb.Migrate(t.Context(), empty), cdb.ErrVersion)
		other := filepath.Join(dir, "other.cdb")
		change(t, other, "CREATE TABLE notes (x)")
		before := bytesOf(t, other)
		require.ErrorIs(t, cdb.Migrate(t.Context(), other), cdb.ErrVersion)
		_, err := cdb.Open(t.Context(), other)
		require.ErrorIs(t, err, cdb.ErrVersion)
		require.Equal(t, before, bytesOf(t, other))
	})

	t.Run("at once", func(t *testing.T) {
		for name, tc := range map[string]struct {
			path string
			run  func(context.Context, string) error
		}{
			"create": {path: filepath.Join(t.TempDir(), "new.cdb"), run: func(ctx context.Context, path string) error {
				db, err := cdb.Open(ctx, path)
				if err != nil {
					return err
				}
				return db.Close()
			}},
			"migrate": {path: released(t), run: cdb.Migrate},
		} {
			t.Run(name, func(t *testing.T) {
				var wait sync.WaitGroup
				errs := make([]error, 8)
				for i := range errs {
					wait.Go(func() { errs[i] = tc.run(t.Context(), tc.path) })
				}
				wait.Wait()
				for _, err := range errs {
					require.NoError(t, err)
				}
				db, err := cdb.OpenReadOnly(t.Context(), tc.path)
				require.NoError(t, err)
				defer db.Close()
				latest, err := cdb.Minor()
				require.NoError(t, err)
				var versions int64
				require.NoError(t, db.QueryRow("SELECT count(*) FROM schema_versions").Scan(&versions))
				require.Equal(t, latest, versions)
			})
		}
	})
}

func TestVersion1(t *testing.T) {
	opens := map[string]func(context.Context, string) error{"migrate": cdb.Migrate}
	for name, open := range map[string]func(context.Context, string) (*sql.DB, error){"open": cdb.Open, "quick": cdb.OpenQuick, "quick write": cdb.OpenQuickWrite, "read-only": cdb.OpenReadOnly} {
		opens[name] = func(ctx context.Context, path string) error {
			_, err := open(ctx, path)
			return err
		}
	}

	t.Run("refused unchanged", func(t *testing.T) {
		path := v1test.File(t, "..", "")
		before := bytesOf(t, path)
		for name, open := range opens {
			require.ErrorIs(t, open(t.Context(), path), cdb.ErrVersion, name)
			require.Equal(t, before, bytesOf(t, path), name)
		}
	})

	t.Run("writes refused", func(t *testing.T) {
		db, err := sql.Open("sqlite", v1test.File(t, "..", ""))
		require.NoError(t, err)
		defer db.Close()
		require.ErrorIs(t, cdb.Save(t.Context(), db, cdb.Library{}), cdb.ErrVersion)
		require.ErrorIs(t, cdb.MovePlaylistTrack(t.Context(), db, v1test.Playlist, 0, 0), cdb.ErrVersion)
		require.ErrorIs(t, cdb.SetPlaylistTracks(t.Context(), db, v1test.Playlist, nil, nil), cdb.ErrVersion)
	})

	t.Run("refused with an interrupted write", func(t *testing.T) {
		src, path := v1test.File(t, "..", ""), filepath.Join(t.TempDir(), "copy.cdb")
		writer, err := sql.Open("sqlite", src)
		require.NoError(t, err)
		defer writer.Close()
		writer.SetMaxOpenConns(1)
		_, err = writer.Exec("PRAGMA cache_size=1; BEGIN; UPDATE tracks SET title='Interrupted'; UPDATE waveforms SET data=zeroblob(100000)")
		require.NoError(t, err)
		file, journal := bytesOf(t, src), bytesOf(t, src+"-journal")
		require.NoError(t, os.WriteFile(path, file, 0o644))
		require.NoError(t, os.WriteFile(path+"-journal", journal, 0o644))
		for name, open := range opens {
			require.ErrorIs(t, open(t.Context(), path), cdb.ErrVersion, name)
			require.Equal(t, file, bytesOf(t, path), name)
			require.Equal(t, journal, bytesOf(t, path+"-journal"), name)
		}
	})
}

func TestDryMigrate(t *testing.T) {
	labels := func(step cdb.MigrationStep) []string {
		var out []string
		for _, c := range step.Changes {
			out = append(out, c.String())
		}
		return out
	}

	t.Run("older minor version", func(t *testing.T) {
		path := released(t)
		before := bytesOf(t, path)
		minor, steps, err := cdb.DryMigrate(t.Context(), path)
		require.NoError(t, err)
		require.Zero(t, minor)
		latest, err := cdb.Minor()
		require.NoError(t, err)
		require.Len(t, steps, int(latest))
		require.Equal(t, []string{"+table schema_versions"}, labels(steps[0]))
		require.Equal(t, []string{"+catalog_tracks.track_count INTEGER NULL", "+catalog_tracks.disc_count INTEGER NULL", "+tracks.track_count INTEGER NULL", "+tracks.disc_count INTEGER NULL"}, labels(steps[1]))
		require.Equal(t, []string{"+waveforms.data_packed BLOB NULL"}, labels(steps[2]))
		for i, step := range steps {
			require.Equal(t, int64(i+1), step.Minor)
			require.Equal(t, cdb.MinorBump, step.Bump())
		}
		require.Equal(t, before, bytesOf(t, path))
	})

	t.Run("latest", func(t *testing.T) {
		path := released(t)
		require.NoError(t, cdb.Migrate(t.Context(), path))
		minor, steps, err := cdb.DryMigrate(t.Context(), path)
		require.NoError(t, err)
		latest, err := cdb.Minor()
		require.NoError(t, err)
		require.Equal(t, latest, minor)
		require.Empty(t, steps)
	})

	t.Run("change that needs a major version", func(t *testing.T) {
		path := released(t)
		require.NoError(t, cdb.Migrate(t.Context(), path))
		withNext(t, "CREATE TRIGGER tracks_insert BEFORE INSERT ON tracks BEGIN SELECT 1; END;\n"+nextMigration)
		before := bytesOf(t, path)
		_, steps, err := cdb.DryMigrate(t.Context(), path)
		require.NoError(t, err)
		require.Len(t, steps, 1)
		require.Equal(t, cdb.MajorBump, steps[0].Bump())
		require.Contains(t, labels(steps[0]), "new trigger tracks_insert")
		require.Equal(t, before, bytesOf(t, path))
	})

	t.Run("migration that fails", func(t *testing.T) {
		path := released(t)
		latest, err := cdb.Minor()
		require.NoError(t, err)
		withNext(t, "ALTER TABLE tracks ADD COLUMN title TEXT;\n"+nextMigration)
		before := bytesOf(t, path)
		minor, steps, dryErr := cdb.DryMigrate(t.Context(), path)
		var failed *cdb.MigrationError
		require.ErrorAs(t, dryErr, &failed)
		require.Equal(t, latest+1, failed.Minor)
		require.Zero(t, minor)
		require.Len(t, steps, int(latest))
		require.Equal(t, before, bytesOf(t, path))
		err = cdb.Migrate(t.Context(), path)
		require.Equal(t, dryErr.Error(), err.Error())
		require.ErrorContains(t, err, fmt.Sprintf("2.%d: FAILS: SQL logic error: duplicate column name: title", latest+1))
		require.Equal(t, before, bytesOf(t, path))
	})

	t.Run("result that fails the checks", func(t *testing.T) {
		path := released(t)
		change(t, path, "UPDATE catalogs SET kind = 'folder' WHERE kind = 'main'")
		before := bytesOf(t, path)
		_, steps, dryErr := cdb.DryMigrate(t.Context(), path)
		var uncommitted *cdb.CommitError
		require.ErrorAs(t, dryErr, &uncommitted)
		require.ErrorContains(t, dryErr, "would not commit: cdb requires exactly one main catalog row")
		latest, err := cdb.Minor()
		require.NoError(t, err)
		require.Len(t, steps, int(latest))
		require.Equal(t, before, bytesOf(t, path))
		err = cdb.Migrate(t.Context(), path)
		require.Equal(t, dryErr.Error(), err.Error())
		require.Equal(t, before, bytesOf(t, path))
	})

	t.Run("version 1", func(t *testing.T) {
		_, _, err := cdb.DryMigrate(t.Context(), v1test.File(t, "..", ""))
		require.ErrorIs(t, err, cdb.ErrVersion)
		require.ErrorContains(t, err, "cdb migrate -o")
	})
}
