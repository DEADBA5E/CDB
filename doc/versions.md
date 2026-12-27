# Versions

For anyone who reads or writes `.cdb` files, with the Go packages here or without them.

## The version of a file

| | Major, as in **2**.1 | Minor, as in 2.**1** |
| --- | --- | --- |
| Where | `PRAGMA user_version` | `SELECT max(minor) FROM schema_versions`; 0 if there is no such table |
| Can change | Anything | Adds tables, indexes that aren't unique, partial or on an expression, and columns that are nullable or have a default |
| Upgrade | Copy to a new file | In place |
| A program that doesn't know it | Refuses the file | Reads and writes it |

An older program may see less in a file of a newer minor version, such as no value where a new column holds it, but never something wrong. A change that can't promise that is a new major version.

Version 2 has these minor versions:

- 2.0: the schema of CDB 0.6 and earlier.
- 2.1: `schema_versions`, and the `waveforms_kind` index.
- 2.2: the track and disc totals, `track_count` and `disc_count`, of tracks and catalog tracks.
- 2.3: `waveforms.data_packed`, a waveform's entries packed about half the size, for a row whose `data` is null. A program that doesn't know it sees no entries in a packed row, and if it writes `data`, `data` wins.

`goose_db_version`, in files from CDB 0.6 and earlier, means nothing. CDB 0.6 needs that table, so it can open a file upgraded from 2.0 to 2.1 but not one made at 2.1 or later.

## Read and write files

1. Check that `PRAGMA user_version` is a major version you know. Refuse the file if it isn't.
2. Look for the tables and columns you need, for example with `PRAGMA table_info(tracks)`. Treat a missing column as null, or as its default if it has one. You don't need the minor version for this.
3. Ignore tables and columns you don't know.
4. Run `PRAGMA foreign_keys = ON` on every connection that writes.
5. Name the columns in every `INSERT`, and change rows with `UPDATE` or `ON CONFLICT DO UPDATE`. `INSERT OR REPLACE` and deleting a row to insert it again lose the columns you don't know.
6. Where a new column holds the same thing as an old one in another form, the old column wins when it isn't null. An older program may have written it since.

[spec.md](spec.md) describes every table and column, and [`contract/db.sql`](../contract/db.sql) is the whole current schema. [`testdata/samples`](../testdata/samples) has a file of each version to test with.

## Create and upgrade files

The files in [`v2/migrations`](../v2/migrations) are plain SQL, numbered by minor version. Each one records its own version. To create a file, run them all, in order. To upgrade one, run every one after its minor version, in order. A file whose `schema_versions` skips a number lacks what that version adds, and the Go package refuses it. Use one transaction, and stop at the first error:

```sh
sqlite3 -bail main.cdb "BEGIN IMMEDIATE" ".read v2/migrations/01_schema_versions.sql" "COMMIT"
```

`cdb migrate main.cdb` does the same and checks the result before it commits.
`cdb migrate -n main.cdb` does all of it and then rolls it back, writing nothing, and lists what each version adds, such as `+table schema_versions`. It fails if a migration fails, if the result fails the checks, or if a change needs a new major version.

Upgrading is up to the person or program that owns the file. The Go package never does it on its own:

| | `v2.Open`, `v2.OpenQuickWrite` | `v2.OpenReadOnly`, `v2.OpenQuick` |
| --- | --- | --- |
| No file | `Open` makes one of the latest version | Fails |
| Older minor version | `ErrNeedsMigration`; call `v2.Migrate` | Opens, with missing columns null or at their default |
| Newer minor version | Opens | Opens |
| Another major version | `ErrVersion` | `ErrVersion` |

`cdb.FileVersion` tells which package opens a file. `v1` has its own schema and queries for version 1, and `migrate.V1ToV2` copies such a file to version 2. Nothing makes version 1 look like version 2 in place.

## Add a minor version

A minor version can change until it is in a release. After that it is frozen.

1. Add `v2/migrations/NN_<name>.sql`, where `NN` is the minor version. Start it with `SELECT 1 WHERE (SELECT max(minor) FROM schema_versions) IS NOT MM AND json_extract('{}', 'migration NN needs version 2.MM');`, `MM` the minor version before, so that it fails on a file that skipped one. End it with `INSERT INTO schema_versions (applied_at, minor) VALUES (strftime('%Y-%m-%dT%H:%M:%fZ'), NN);`. `TestAdditive` fails if it does more than add to the schema.
2. Describe each new table and column in a trailing comment. For an added column, put it after the semicolon: `ALTER TABLE tracks ADD COLUMN x INTEGER; -- What x is.`
3. Add new columns at the end of the column lists in `v2/queries.sql`. Then run `god fix`.
4. Run `go test ./v2 -run TestSpec -update`, `go test . -run TestSamples -update` and `god contract generate`.
