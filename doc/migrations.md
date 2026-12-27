# Migrations

Version 2 is frozen. `migrations/00002_schema.sql` never changes, and the schema grows by migrations that only add to it, so a file can be upgraded in place and tools of different ages share it.

## Decisions

1. **Two numbers.** `PRAGMA user_version` is the major version, 2. The highest migration in `goose_db_version` is the file's level. A migration never sets `user_version`, so tools see the same major version at every level.
2. **Upgrade on write.** `Open` and `OpenQuickWrite` apply the migrations a file lacks, in one `BEGIN IMMEDIATE` transaction that rereads the level first, and commit only if the result passes the full validation: version, shape, integrity and invariants. A file that fails is left exactly as it was. A new file is made the same way, its whole schema in one transaction, so no other connection ever sees a partial level. Writers already change the file; a second process waiting on the lock finds it migrated.
3. **No automatic backup.** A failed migration rolls back and leaves the file's bytes unchanged. `cdb migrate -backup FILE...` copies each file to `FILE.bak` with `VACUUM INTO` first, for anyone who wants one.
4. **Read-only opens never migrate, and read any level.** On a file older than the code, `OpenReadOnly` and `OpenQuick` add temporary views that select the columns it lacks as NULL and the tables it lacks as empty, generated from the shapes of its level and the current one, so queries see the current schema. Nothing is written, so this works on read-only media and waits on no lock. Strict in what we write, liberal in what we read.
5. **Older code reads and writes newer files.** A file may have tables, columns and indexes a tool doesn't know: its checks require only what it knows. Its queries name their columns, so its inserts leave new columns null and its upserts leave them alone. `Load` then `Save` into another file drops what the tool doesn't know. The exception is a migration that changes where or how existing data must be read: additive doesn't mean an older reader still reads it right. Such a migration raises the file's minimum reader level, `meta.min_reader_level`, to its own number, and code that knows fewer migrations refuses the file with `cdb.ErrTooNew`, for reading and writing alike, before it changes anything. A migration that only adds leaves it alone. Its author decides which kind it is. A file without the `meta` table has 0.
6. **Additive only.** A migration may add a nullable column, or one with a default, a table or an index. Renaming, dropping or retyping anything, a trigger, or a new rule on an existing column is a new major version.
7. **Shapes come from the migrations.** The shape a file needs at a level is made by applying the migrations up to it to an empty database, so there are no shape files.
8. **No downgrades.** Migrations have no `-- +goose Down` section.
9. **A new major version** continues the same chain: its migration sets `user_version = 3`, and only `cdb migrate`, with a backup it always makes, applies it. Version 1 stays a separate read-only path.
10. **Packed waveforms raise the minimum reader level.** Migration 4 adds `waveforms.data_packed`; a packed row has `data` null. It adds no column an older reader would miss, yet code that knows level 3 would see such a row as having no waveform, so migration 4 makes the `meta` table and sets `min_reader_level` to 4: level-3 code refuses the file instead. Readers use `cdb.WaveformData`, writers pack through `Save`, and `cdb pack -vacuum FILE...` packs existing rows.

## Adding a migration

1. Add `migrations/0000N_<name>.sql`: `-- +goose Up`, then plain statements. Put each added column's description after the semicolon on its line: `ALTER TABLE tracks ADD COLUMN x INTEGER; -- What x is.`
2. Add new columns at the end of the column lists in `queries.sql`, since `library.go` converts between row structs, then run `god fix`.
3. Select new columns as `NULL` in `v1/views.sql`.
4. Decide whether code that doesn't know the migration still reads the file right. If the migration changes where or how existing data must be read, as packing does, end it with `INSERT OR REPLACE INTO meta (id, min_reader_level) VALUES (1, N);`, N its own number. A migration that only adds leaves it alone.
5. Run `go test . -run TestSpec -update`, `god contract generate`, `god vet` and `go test ./...`.

Leave `testdata/baseline` alone. It holds a level 2 file, schema and data, and `TestMigrations` upgrades it to the latest level, keeping every row and matching a new file's `sqlite_schema`.

## Existing files

Every version 2 file written before migrations is level 2, with or without the `waveforms_kind` index, which `00003` makes if missing. The track and disc totals `00003` adds start empty: a folder import fills a file's totals the next time the file changes, since it skips files that haven't, and a backfill from the source, such as an iTunes XML export, fills them at once. The first write, or `cdb migrate`, brings it to the latest level. Tools that pin a CDB release from before migrations reject later levels, so update them before migrating shared libraries.
