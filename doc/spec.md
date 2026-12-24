# CDB Specification

## Rationale

AlphaTheta (Pioneer), Algoriddim, and Native Instruments lock up DJ music libraries in proprietary formats like [OneLibrary](https://alphatheta.com/en/onelibrary/).

CDB keeps track metadata, beat grids, cues, phrases, waveforms, artwork, and source observations together in an inspectable SQLite file, independently of audio tags and device-specific databases. It is an open format for catalogs of DJ music that any tool can read and write.

## Version

This specification is version 1. A CDB file records its schema version in SQLite `PRAGMA user_version`, and `user_version` equals the last applied [Goose](https://github.com/pressly/goose) migration in `goose_db_version`.

Version 1 is the schema in [`migrations/00001_schema.sql`](../migrations/00001_schema.sql), which started as [deadcatalog](https://github.com/nzoschke/deadcatalog)'s catalog schema. It is pre-release and may still change in place; there is no migration path for pre-release files. After 1.0, applied migrations are immutable: later versions append forward migrations and must preserve the populated [baseline fixture](../testdata/baseline/data.sql). Readers and writers reject files whose version, columns, foreign keys or indexes don't match a version they support, without changing them.

## Engine

CDB files are [SQLite](https://sqlite.org/) databases. SQLite is broadly available, easy to inspect, and supported by most programming languages and operating systems. Writers enable foreign keys on every connection.

Timestamp columns end in `_at` and are declared `DATETIME`. They hold UTC [RFC 3339](https://www.rfc-editor.org/rfc/rfc3339) text with millisecond precision, such as `2026-11-29T12:00:00.000Z`, the format SQLite's `strftime('%Y-%m-%dT%H:%M:%fZ')` writes, so they sort as text. A date without a time, such as a release date, is midnight UTC on that day.

Tempos are integers named `bpm_100`: BPM multiplied by 100, so 128.5 BPM is `12850`. Keys are [Camelot](https://mixedinkey.com/camelot-wheel/) values, `1A` to `12B`.

## Files

CDB files use the `.cdb` extension. One schema serves two layouts:

- A library file, such as `main.cdb`, describes an entire music library, its source catalogs and their playlists.
- A track-local sidecar sits next to an audio file as `<audio file>.cdb` and describes that one track: metadata, analysis, artwork, waveforms and the original analysis files.

```text
dbs/main.cdb
tracks/Artist/Album/01 - First Track.mp3
tracks/Artist/Album/01 - First Track.mp3.cdb
tracks/Artist/Album/02 - Second Track.flac
```

Data flows up from device exports, sidecars and source catalogs into a library during import, and back down from a library into sidecars and device exports.

`tracks.file_path` is one slash-separated path relative to the library's content root, and `tracks.file_name` is its basename. A path does not establish that the audio exists. Sidecars use basenames; libraries exported to a USB volume use paths relative to the volume.

## Identity and invariants

Every record is identified by a UUIDv7 string in its `uuid` column, and references use `<table>_uuid` columns. Child rows of an analysis or a track are keyed by their parent's UUID and an index.

Every file has exactly one catalog with `kind = 'main'`, which represents the file itself; creating the schema inserts it with a new UUID and `name = 'main'`. It has no source URI or source audio. Every other catalog is a source, such as a rekordbox library or a USB export.

A valid file has:

- exactly one main catalog;
- nonempty identities and child keys;
- no playlist cycles, cross-catalog parents, folders containing tracks, or track-bearing playlists used as parents (empty playlists used as folders, as device libraries write them, are allowed);
- at most one selected analysis per track, enforced by a unique index; unselected history is kept.

Repeated playlist membership is intentional: position, not track identity, identifies an entry. Several source observations can share one canonical track.

## Schema

### Tracks and Playlists

#### `tracks`

| Field | Description |
| --- | --- |
| `added_at` | When the source added the track. |
| `album_uuid` | Album for the track, when known. |
| `artist_uuid` | Primary artist for the track, when known. |
| `bitrate` | Encoded audio bitrate reported by the source. |
| `bpm_100` | Tempo: BPM multiplied by 100. |
| `color` | Track color tag. |
| `comment` | Freeform track comment tag. |
| `composer_uuid` | Composer artist, when known. |
| `disc_number` | Disc number within a multi-disc release. |
| `duration` | Track duration in seconds. |
| `file_name` | Canonical content basename. |
| `file_path` | Canonical Artist/Album/filename path relative to the content root; does not imply the file exists. |
| `file_size` | Source file size in bytes. |
| `genre` | Track genre tag. |
| `isrc` | Canonical ISRC, when promoted from source metadata. |
| `key` | Musical key stored as a Camelot value. |
| `mix_name` | Mix, subtitle, or version tag. |
| `original_artist_uuid` | Original artist, when known. |
| `play_count` | Source play count. |
| `rating` | Source rating value. |
| `record_label` | Track record label tag. |
| `released_at` | Release date tag. |
| `remixer_uuid` | Remixer artist, when known. |
| `sample_depth` | Audio sample depth in bits. |
| `sample_rate` | Audio sample rate in hertz. |
| `title` | Track title. |
| `track_number` | Track number within the release. |
| `uuid` | Stable canonical track identifier. |
| `year` | Release year. |

#### `artists`

| Field | Description |
| --- | --- |
| `name` | Artist name. |
| `uuid` | Artist identifier. |

#### `albums`

| Field | Description |
| --- | --- |
| `artist_uuid` | Album artist, when known. |
| `name` | Album name. |
| `uuid` | Album identifier. |

#### `artwork_files`

| Field | Description |
| --- | --- |
| `data` | Artwork bytes. A cover embedded in an audio file is saved as a JPEG of at most 240 by 240 pixels, or as it is when it can't be decoded; the full one stays in the file. |
| `file_index` | Source artwork slot or stable ordering index for the track. |
| `kind` | Artwork role, such as small, large, or thumbnail. |
| `mime` | Artwork MIME type. |
| `path` | Source artwork file path. |
| `provider` | Import provider that produced this artwork row. |
| `sha256` | SHA-256 hash of the artwork bytes, when available. |
| `track_uuid` | Canonical track that owns this artwork file. |

#### `catalog_tracks`

| Field | Description |
| --- | --- |
| `added_at` | Source catalog timestamp for when the track was added. |
| `album` | Source-observed album name. |
| `album_artist` | Source-observed album artist name. |
| `artist` | Source-observed track artist name. |
| `audio_fingerprint` | Optional decoded-audio fingerprint captured from the source observation, such as `flac-md5:` and the MD5 in a FLAC file's header. |
| `audio_sha256` | Optional decoded-audio hash captured from the source observation. |
| `bitrate` | Source-observed audio bitrate. |
| `bpm_100` | Source-observed tempo: BPM multiplied by 100. |
| `catalog_uuid` | Catalog that observed this track. |
| `color` | Source-observed color label. |
| `comment` | Source-observed track comment. |
| `composer` | Source-observed composer name. |
| `disc_number` | Source-observed disc number. |
| `duration` | Source-observed duration in seconds. |
| `external_ids` | Provider-specific source identifiers as a JSON object. |
| `file_name` | Source-observed audio file name. |
| `file_path` | Source-observed audio file path. |
| `file_sha256` | Optional container file hash captured from the source observation. |
| `file_size` | Source-observed audio file size in bytes. |
| `file_uri` | Source file URI as observed in the catalog; NULL when none was observed or, in a `folder` or `file` catalog, when the file was gone at the last import. |
| `genre` | Source-observed genre. |
| `isrc` | Source-observed ISRC, when available. |
| `key` | Source-observed Camelot key. |
| `mix_name` | Source-observed mix or version name. |
| `observed_at` | When this catalog observation was captured. It stays the same when a file changed but its audio didn't. An analysis older than its file's observation is out of date. |
| `original_artist` | Source-observed original artist name. |
| `play_count` | Source-observed play count. |
| `provider` | Import provider that produced this observation. |
| `rating` | Source-observed rating. |
| `record_label` | Source-observed record label. |
| `released_at` | Source-observed release date. |
| `remixer` | Source-observed remixer name. |
| `sample_depth` | Source-observed audio sample depth. |
| `sample_rate` | Source-observed audio sample rate. |
| `title` | Source-observed track title. |
| `track_number` | Source-observed track number. |
| `track_uuid` | Canonical track this source observation resolves to. |
| `uuid` | Stable catalog-track observation identifier. |
| `year` | Source-observed release year. |

#### `catalog_playlists`

| Field | Description |
| --- | --- |
| `catalog_uuid` | Catalog that owns this playlist node. |
| `file_modified_at` | Modification time of the playlist's file when its entries were last read or written. |
| `file_path` | The `.m3u` or `.m3u8` file the playlist came from, relative to the catalog's source; NULL when it didn't come from a file. |
| `kind` | Node type, either folder or playlist. |
| `name` | Playlist or folder name. |
| `parent_uuid` | Parent folder in the same catalog, when nested. |
| `position` | Sort position within the parent folder. |
| `uuid` | Stable playlist or folder identifier. |

#### `catalog_playlist_tracks`

| Field | Description |
| --- | --- |
| `catalog_track_uuid` | Observed catalog track included in the playlist. |
| `catalog_uuid` | Catalog that owns both the playlist and observed track. |
| `playlist_uuid` | Playlist that contains this entry. |
| `position` | Sort position inside the playlist. |

The library owns the order of a playlist that came from a file. An import takes the file's entries only when its modification time differs from `file_modified_at`, so a library's own order lasts until someone edits the file. A tool that writes the file records its new modification time.

### Analyses

#### `analyses`

One analysis run of a track. A track can have several; at most one is `selected`.

| Field | Description |
| --- | --- |
| `analyzed_at` | When the analysis ran. |
| `audio_path` | The audio file the analysis read. |
| `bpm_100` | The analysis's tempo: BPM multiplied by 100. |
| `gain` | Linear auto gain to reach -10 LUFS, `10^((-10 - lufs) / 20)`, as rekordbox stores it. |
| `key` | The analysis's Camelot key. |
| `lufs` | Integrated loudness in LUFS (EBU R128). |
| `peak` | Sample peak, where full scale is 1. |
| `phrase_end_beat` | The beat that ends the last phrase in `phrases`. |
| `provider` | What produced the analysis, such as `rekordbox` or `deadbea7`. |
| `selected` | 1 for the analysis readers should use, else 0. |
| `track_uuid` | The analyzed track. |
| `uuid` | Analysis identifier. |
| `version` | The provider's version. |

### Beat grids

`beats.beats_json` holds an analysis's beat grid as a compact JSON array with one `[beat_number, bpm_100, time_ms, time_us]` integer array per beat, in time order. It carries the same per-beat values as rekordbox's ANLZ beat grid tags:

| Value | ANLZ | Meaning |
| --- | --- | --- |
| `beat_number` | `PQTZ` `u16` | The beat's position in its bar, 1 to 4 (1 is the downbeat). |
| `bpm_100` | `PQTZ` `u16` | Tempo at the beat: BPM multiplied by 100. |
| `time_ms` | `PQTZ` `u32` | Time from the start of the audio in milliseconds. |
| `time_us` | `PQT2` `u16` fraction | Exact time in microseconds: `time_ms * 1000 + fraction`. |

`time_us - time_ms * 1000` is PQT2's per-beat 16-bit fraction, from 0 to 65535. It is usually below 1000, but rekordbox doesn't carry it into the milliseconds, so it can be larger.

Every value must fit its ANLZ field: `beat_number` from 1 to 4, `bpm_100` from 0 to 65535, `time_ms` from 0 to 4294967295, and the fraction from 0 to 65535. Readers and writers reject a grid with any value outside these ranges. An empty grid is `[]`.

The PQT2 header's analysis type, beat adjust offset and beat number offset have no columns; writers that need them keep the original tag in `analysis_files`.

### Waveforms

`waveforms.data` holds the entries of one rekordbox ANLZ waveform tag, without the tag's header. `kind` is the tag's name. An overview spreads its entries evenly over the whole track; a detail waveform has `rate` entries per second.

| `kind` | Entries | Bytes | Entry |
| --- | --- | --- | --- |
| `PWAV` | 400 | 1 | Height in the low 5 bits, color in the high 3. |
| `PWV2` | 100 | 1 | Height, 1 to 15. |
| `PWV3` | 150 per second | 1 | Height in the low 5 bits, color in the high 3. |
| `PWV4` | 1200 | 6 | Highest and lowest sample as signed bytes, bass peak, then low, mid and high band levels, 0 to 127. |
| `PWV5` | 150 per second | 2 | Big-endian: red, green and blue (low, mid and high band) in 3 bits each from the top, then height in 5 bits; the low 2 bits are 0. |
| `PWV6` | 1200 | 3 | Low, mid and high band levels. |
| `PWV7` | 150 per second | 3 | Low, mid and high band levels. |

## All Tables

- `catalogs`: The owning main catalog plus source catalogs such as Rekordbox.app, USB exports, and track-local catalogs.
- `catalog_files`: Source catalog file snapshots captured for backup and disaster recovery.
- `artists`: Normalized artist names referenced by canonical track metadata.
- `albums`: Normalized album names and optional album artists referenced by canonical track metadata.
- `tracks`: Canonical track metadata shared across source catalogs and duplicate source rows.
- `artwork_files`: Track-owned artwork payloads or file references.
- `analyses`: Analysis runs for canonical tracks. The selected row is preferred for exports.
- `analysis_files`: Source or output files associated with an analysis.
- `beats`: Beat grid entries for an analysis.
- `cues`: Cue and loop entries for an analysis.
- `phrases`: Phrase and structure segments for an analysis.
- `vbr_info`: Variable bitrate metadata for an analysis.
- `waveforms`: Waveform payloads for an analysis.
- `catalog_tracks`: Observed source-catalog tracks or files inside a catalog, linked to canonical tracks.
- `catalog_playlists`: Playlist and folder tree nodes for one catalog.
- `catalog_playlist_tracks`: Ordered playlist entries pointing at observed catalog tracks.

## Relationships

```mermaid
flowchart TB
  table_catalogs["catalogs"]
  table_catalog_files["catalog_files"]
  table_artists["artists"]
  table_albums["albums"]
  table_tracks["tracks"]
  table_artwork_files["artwork_files"]
  table_analyses["analyses"]
  table_analysis_files["analysis_files"]
  table_beats["beats"]
  table_cues["cues"]
  table_phrases["phrases"]
  table_vbr_info["vbr_info"]
  table_waveforms["waveforms"]
  table_catalog_tracks["catalog_tracks"]
  table_catalog_playlists["catalog_playlists"]
  table_catalog_playlist_tracks["catalog_playlist_tracks"]

  table_albums -->|"artist_uuid"| table_artists
  table_analyses -->|"track_uuid"| table_tracks
  table_analysis_files -->|"analysis_uuid"| table_analyses
  table_artwork_files -->|"track_uuid"| table_tracks
  table_beats -->|"analysis_uuid"| table_analyses
  table_catalog_files -->|"catalog_uuid"| table_catalogs
  table_catalog_playlist_tracks -->|"catalog_uuid, playlist_uuid"| table_catalog_playlists
  table_catalog_playlist_tracks -->|"catalog_uuid, catalog_track_uuid"| table_catalog_tracks
  table_catalog_playlists -->|"catalog_uuid, parent_uuid"| table_catalog_playlists
  table_catalog_playlists -->|"catalog_uuid"| table_catalogs
  table_catalog_tracks -->|"catalog_uuid"| table_catalogs
  table_catalog_tracks -->|"track_uuid"| table_tracks
  table_cues -->|"analysis_uuid"| table_analyses
  table_phrases -->|"analysis_uuid"| table_analyses
  table_tracks -->|"album_uuid"| table_albums
  table_tracks -->|"artist_uuid; composer_uuid; original_artist_uuid; remixer_uuid"| table_artists
  table_vbr_info -->|"analysis_uuid"| table_analyses
  table_waveforms -->|"analysis_uuid"| table_analyses
```

- `albums.artist_uuid` -> `artists.uuid`
- `analyses.track_uuid` -> `tracks.uuid`
- `analysis_files.analysis_uuid` -> `analyses.uuid`
- `artwork_files.track_uuid` -> `tracks.uuid`
- `beats.analysis_uuid` -> `analyses.uuid`
- `catalog_files.catalog_uuid` -> `catalogs.uuid`
- `catalog_playlist_tracks.catalog_uuid, catalog_track_uuid` -> `catalog_tracks.catalog_uuid, uuid`
- `catalog_playlist_tracks.catalog_uuid, playlist_uuid` -> `catalog_playlists.catalog_uuid, uuid`
- `catalog_playlists.catalog_uuid` -> `catalogs.uuid`
- `catalog_playlists.catalog_uuid, parent_uuid` -> `catalog_playlists.catalog_uuid, uuid`
- `catalog_tracks.catalog_uuid` -> `catalogs.uuid`
- `catalog_tracks.track_uuid` -> `tracks.uuid`
- `cues.analysis_uuid` -> `analyses.uuid`
- `phrases.analysis_uuid` -> `analyses.uuid`
- `tracks.album_uuid` -> `albums.uuid`
- `tracks.artist_uuid` -> `artists.uuid`
- `tracks.composer_uuid` -> `artists.uuid`
- `tracks.original_artist_uuid` -> `artists.uuid`
- `tracks.remixer_uuid` -> `artists.uuid`
- `vbr_info.analysis_uuid` -> `analyses.uuid`
- `waveforms.analysis_uuid` -> `analyses.uuid`

## Related Reading

- [xkcd 927: Standards](https://xkcd.com/927/)
