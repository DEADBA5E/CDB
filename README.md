# CDB

CDB is an open file format for DJ music libraries. A `.cdb` file is a SQLite database that holds tracks, playlists, cues, beat grids, waveforms and artwork, so any tool can read and write them.

DJ software locks this data in proprietary databases that every tool has to reverse-engineer, and audio tags can't hold most of it. CDB keeps it in one file you can open with `sqlite3`. Audio stays in its own files.

This repo has the format's [full specification](doc/spec.md), its [schema](migrations/00001_schema.sql), a `cdb` command that imports music folders, and a pure Go library that also imports and exports rekordbox USB drives.

> Version 1 is pre-release. The schema can still change, with no migration path for existing files.

## Try it

Import a folder of music, then query it:

```sh
go install github.com/DEADBA5E/CDB/cmd/cdb@latest
cdb import ~/Music

sqlite3 -header -column ~/Music/main.cdb "
  SELECT t.title, a.name AS artist, t.bpm_100 / 100.0 AS bpm, t.key
  FROM tracks t LEFT JOIN artists a ON a.uuid = t.artist_uuid
  LIMIT 10"
```

The import reads the tags and artwork of every audio file, and turns each `.m3u` or `.m3u8` into a playlist. It writes to the library that covers the folder, or makes a new `main.cdb` in it; use `-o LIBRARY.cdb` to choose another.

Import again to pick up new, changed and moved files. Analyses, edited metadata and playlists made in the library stay, and so do tracks whose file is gone. A playlist you reordered keeps its order until its file is edited.

## The format

This is the short version. [doc/spec.md](doc/spec.md) is the full specification. Running `.schema` on any `.cdb` file in `sqlite3` also shows what each table and column means.

### Files

One schema serves two kinds of file:

- A **library**, such as `main.cdb`, describes a whole music collection and the sources it came from.
- A **sidecar**, such as `track.mp3.cdb`, sits next to one audio file and describes that track.

### Data model

```mermaid
flowchart LR
  catalogs --> catalog_tracks --> tracks
  catalogs --> catalog_playlists --> catalog_playlist_tracks --> catalog_tracks
  tracks --> analyses --> data["beats, cues, phrases, waveforms"]
```

- A **catalog** is a source, such as a music folder or a rekordbox USB. It keeps its own playlists and its own view of each track. Every file also has one `main` catalog that represents the file itself.
- A **track** is the canonical recording. Several catalog tracks can point to one track.
- An **analysis** is one tool's reading of a track. A track can have several, with at most one selected.

### Tables

| Tables | Contents |
| --- | --- |
| `catalogs`, `catalog_files` | Sources, and snapshots of their original database files |
| `catalog_tracks` | Each source's own metadata for a track |
| `catalog_playlists`, `catalog_playlist_tracks` | Each source's folders, playlists and ordered entries |
| `tracks`, `artists`, `albums`, `artwork_files` | Canonical tracks and their metadata |
| `analyses`, `analysis_files` | Analysis runs with tempo, key and loudness, and their original files |
| `beats`, `cues`, `phrases`, `waveforms`, `vbr_info` | The details of one analysis |

### Conventions

| Value | Stored as | Example |
| --- | --- | --- |
| Identity | UUIDv7 text in `uuid`, referenced by `<name>_uuid` | `track_uuid` |
| Tempo | Integer BPM × 100 in `bpm_100` | `12850` is 128.5 BPM |
| Key | Camelot, `1A` to `12B` | `8A` is A minor |
| Time | UTC RFC 3339 text with milliseconds, in `_at` columns | `2026-11-29T12:00:00.000Z` |
| Audio path | Slash-separated, relative to the library's content root | `Artist/Album/01 - Track.mp3` |
| Beat grid | JSON array of `[beat_number, bpm_100, time_ms, time_us]` | `[[1,12850,25,25000]]` |

### Compatibility

`PRAGMA user_version` holds the schema version. Tools enable foreign keys when writing, and refuse files whose version or schema they don't support, without changing them.

## Use it from Go

```sh
go get github.com/DEADBA5E/CDB
```

Open a library, list its tracks, and move a playlist's 12th entry to 3rd:

```go
db, err := cdb.Open(ctx, "main.cdb") // creates or validates
if err != nil {
	return err
}
defer db.Close()

tracks, err := cdb.New(db).ListTrackSummaries(ctx) // one per playlist entry, plus tracks in no playlist
if err != nil {
	return err
}
for _, t := range tracks {
	fmt.Println(t.TrackUuid, t.AnalysisUuid != nil)
}
return cdb.MovePlaylistTrack(ctx, db, playlistUUID, 12, 3)
```

`db` is a standard `*sql.DB`, and `cdb.New` has typed queries for tracks, playlists, beat grids, cues, phrases and waveforms. To read without writing, use `cdb.OpenReadOnly`, or `cdb.OpenQuick` to skip checking the data.

| Package | Use |
| --- | --- |
| `cdb` | Open, validate, query and save libraries |
| `folder` | Sync a library with a music folder, and write playlists back to `.m3u` |
| `onelib` | Import and export rekordbox [OneLibrary](doc/onelib.md) USB drives |
| `source` | Find the library a folder, audio file or `.cdb` belongs to |
| `cli` | Build commands with the same flags, help and exit codes as `cdb` |

`onelib` keeps beat grids, phrases and waveforms as the original ANLZ files, and doesn't parse them into tables yet.

## License

[MIT](LICENSE)
