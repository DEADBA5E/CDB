# CDB

An open file format for DJ libraries. A `.cdb` file is a SQLite database that holds tracks, beat grids, cues, phrases, loudness, waveforms, artwork and playlists, plus a record of every source they came from.

## Why

DJ software keeps its libraries in proprietary formats, such as rekordbox's [OneLibrary](https://alphatheta.com/en/onelibrary/) and the databases of Serato and Traktor. Building a tool that reads or writes a DJ's library means reverse-engineering each one, and moving a library between apps loses data.

CDB is a single, documented schema for the same data. Any language with SQLite can read and write it, with no SDK.

## What's in a `.cdb`

- **Tracks:** title, artists, album, label, genre, key, tempo, play count, rating, and the file's path, size, bitrate and sample rate.
- **Analyses:** beat grids accurate to the microsecond, cues and loops, phrases, the analysis's own tempo and key, loudness and auto gain, and waveforms. A track can keep several analyses, from rekordbox and from your own tools; one is selected.
- **Artwork:** embedded or referenced, per track.
- **Catalogs:** every source a track was seen in, such as a rekordbox library or a USB export, with that source's own metadata and playlist tree. Duplicates across sources resolve to one track.

One schema serves two layouts: a whole library, or a sidecar next to one audio file.

```text
dbs/main.cdb
tracks/Artist/Album/01 - First Track.mp3
tracks/Artist/Album/01 - First Track.mp3.cdb
tracks/Artist/Album/02 - Second Track.flac
```

## It's just SQLite

```console
$ sqlite3 -header -column main.cdb "SELECT ar.name AS artist, t.title, t.bpm_100 / 100.0 AS bpm, t.key
    FROM tracks t JOIN artists ar ON ar.uuid = t.artist_uuid"
artist  title  bpm     key
------  -----  ------  ---
Artist  Track  123.45  7A

$ sqlite3 main.cdb "SELECT beats_json FROM beats"
[[1,12345,0,0],[2,12345,486,487026]]
```

Each beat is `[beat in bar, BPM × 100, ms, µs]`, the same values as rekordbox's ANLZ beat grid.

```mermaid
flowchart LR
  catalogs --> catalog_tracks --> tracks
  catalogs --> catalog_playlists --> catalog_playlist_tracks --> catalog_tracks
  tracks --> analyses --> beats & cues & phrases & waveforms
  tracks --> artwork_files
```

## Conventions

- Every row has a UUIDv7 `uuid`, and references are `<table>_uuid` columns.
- Tempos are `bpm_100` integers: 128.5 BPM is `12850`.
- Keys are Camelot, `1A` to `12B`.
- Timestamps are `*_at` columns holding UTC RFC 3339 text with milliseconds.

## Status

Version 1 is pre-release and may still change. [deadcatalog](https://github.com/nzoschke/deadcatalog) and [DEADBEA7](https://github.com/DEADBA5E/BEA7) are moving onto it.

## Go

```go
import cdb "github.com/DEADBA5E/CDB"

db, err := cdb.Open(ctx, "main.cdb")         // creates or validates
db, err := cdb.OpenReadOnly(ctx, "main.cdb") // never writes
err = cdb.Validate(ctx, db)                  // version, shape, integrity, invariants
```

The module is pure Go (no cgo).

## More

- [The specification](doc/spec.md): versioning, validity rules, every table and field, and the beat grid's mapping to ANLZ.
- [The schema](migrations/00001_schema.sql).
- Contributing: checks run through [god](https://github.com/DEADBA5E/C0DE); a change to the schema contract needs a maintainer's signed approval.

Yes, [it's another standard](https://xkcd.com/927/).
