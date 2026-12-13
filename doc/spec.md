# CDB Specification

## Rationale

AlphaTheta (Pioneer), Algoriddim, and Native Instruments lock up DJ music libraries in proprietary formats like [OneLibrary](https://alphatheta.com/en/onelibrary/).

CDB keeps track metadata, beat grids, cues, phrases, waveforms, artwork, and source observations together in an inspectable SQLite file, independently of audio tags and device-specific databases. It is an open format for catalogs of DJ music that any tool can read and write.

## Version

This specification is version 1. A CDB file records its schema version in SQLite `PRAGMA user_version`, and `user_version` equals the last applied [Goose](https://github.com/pressly/goose) migration in `goose_db_version`.

Version 1 is the schema in [`migrations/00001_schema.sql`](../migrations/00001_schema.sql), which started as [deadcatalog](https://github.com/nzoschke/deadcatalog)'s catalog schema. It is pre-release and may still change in place; there is no migration path for pre-release files. After 1.0, applied migrations are immutable: later versions append forward migrations and must preserve the populated [baseline fixture](../testdata/baseline/data.sql). Readers and writers reject files whose version, columns, foreign keys or indexes don't match a version they support, without changing them.

## Engine

CDB files are [SQLite](https://sqlite.org/) databases. SQLite is broadly available, easy to inspect, and supported by most programming languages and operating systems. Writers enable foreign keys on every connection.

Timestamp columns end in `_at` and are declared `DATETIME`. They hold UTC [RFC 3339](https://www.rfc-editor.org/rfc/rfc3339) text with millisecond precision, such as `2026-11-29T12:00:00.000Z`, the format SQLite's `strftime('%Y-%m-%dT%H:%M:%fZ')` writes, so they sort as text.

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

Every file has one owning `catalogs` row with `id = 0`, `kind = 'main'`, `uuid = 'main'`, and default `name = 'main'`. The reserved UUID is a local sentinel, not a shared source identity. Its opaque `revision` token covers the whole database; source catalog revisions are empty. Every other catalog is a source, such as a rekordbox library or a USB export.

Portable records (`tracks`, `catalogs`, `catalog_tracks`, `catalog_playlists`, `analyses`, `activities`) are identified by UUIDv7 strings. Integer IDs are local to a file.

`tracks.content_revision` is the shared invalidation token for derived analysis files and sidecars; `tracks.audio_revision` and `tracks.artwork_revision` independently track accepted audio and standalone artwork. Tokens are opaque operational state, not file digests or portable identities, and are empty in portable projections such as sidecars.

A valid file has:

- nonempty identities and child keys;
- no playlist cycles, cross-catalog parents, folders containing tracks, or track-bearing playlists used as parents (empty playlists used as folders, as device libraries write them, are allowed);
- at most one selected analysis per track, enforced by a unique index; unselected history is kept.

Repeated playlist membership is intentional: position, not track identity, identifies an entry. Several source observations can share one canonical track.

## Schema

### Tracks and Playlists

#### `tracks`

| Field | Description |
| --- | --- |
| `album_id` | Album row for the track, when known. |
| `artist_id` | Primary artist row for the track, when known. |
| `artwork_revision` | Independent artwork revision; empty in portable projections. |
| `audio_revision` | Independent accepted-audio revision; empty in portable projections. |
| `bitrate` | Encoded audio bitrate reported by the source. |
| `color` | Track color tag. |
| `comment` | Freeform track comment tag. |
| `composer_id` | Composer artist row, when known. |
| `content_revision` | Opaque track-content token shared by ANLZ and sidecar invalidation; empty in portable projections. |
| `date_added` | Source date the track was added. |
| `disc_number` | Disc number within a multi-disc release. |
| `duration` | Track duration in seconds. |
| `file_name` | Canonical content basename. |
| `file_path` | Canonical Artist/Album/filename path relative to the content root; does not imply the file exists. |
| `file_size` | Source file size in bytes. |
| `genre` | Track genre tag. |
| `isrc` | Canonical ISRC, when promoted from source metadata. |
| `key` | Musical key stored as a Camelot value. |
| `mix_name` | Mix, subtitle, or version tag. |
| `original_artist_id` | Original artist row, when known. |
| `play_count` | Source play count. |
| `rating` | Source rating value. |
| `record_label` | Track record label tag. |
| `release_date` | Release date tag. |
| `remixer_id` | Remixer artist row, when known. |
| `sample_depth` | Audio sample depth in bits. |
| `sample_rate` | Audio sample rate in hertz. |
| `tempo` | BPM multiplied by 100. |
| `title` | Track title. |
| `track_number` | Track number within the release. |
| `uuid` | Stable canonical track identifier. |
| `year` | Release year. |

#### `artists`

| Field | Description |
| --- | --- |
| `id` | Local integer artist identifier. |
| `name` | Artist name. |

#### `albums`

| Field | Description |
| --- | --- |
| `artist_id` | Album artist row, when known. |
| `id` | Local integer album identifier. |
| `name` | Album name. |

#### `artwork_files`

| Field | Description |
| --- | --- |
| `data` | Embedded artwork bytes, when copied into the catalog. |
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
| `audio_fingerprint` | Optional decoded-audio fingerprint captured from the source observation. |
| `audio_sha256` | Optional decoded-audio hash captured from the source observation. |
| `bitrate` | Source-observed audio bitrate. |
| `catalog_uuid` | Catalog that observed this track. |
| `color` | Source-observed color label. |
| `comment` | Source-observed track comment. |
| `composer` | Source-observed composer name. |
| `disc_number` | Source-observed disc number. |
| `duration` | Source-observed duration in seconds. |
| `external_ids` | Provider-specific source identifiers as a JSON object. |
| `file_match_key` | Nullable versioned JSON tuple identifying metadata-and-format match candidates. |
| `file_name` | Source-observed audio file name. |
| `file_path` | Source-observed audio file path. |
| `file_sha256` | Optional container file hash captured from the source observation. |
| `file_size` | Source-observed audio file size in bytes. |
| `file_uri` | Source file URI as observed in the catalog. |
| `genre` | Source-observed genre. |
| `isrc` | Source-observed ISRC, when available. |
| `key` | Source-observed Camelot key. |
| `mix_name` | Source-observed mix or version name. |
| `observed_at` | Timestamp for when this catalog observation was captured. |
| `original_artist` | Source-observed original artist name. |
| `play_count` | Source-observed play count. |
| `provider` | Import provider that produced this observation. |
| `rating` | Source-observed rating. |
| `record_label` | Source-observed record label. |
| `release_date` | Source-observed release date. |
| `remixer` | Source-observed remixer name. |
| `sample_depth` | Source-observed audio sample depth. |
| `sample_rate` | Source-observed audio sample rate. |
| `tempo` | Source-observed tempo in hundredths of a BPM. |
| `title` | Source-observed track title. |
| `track_number` | Source-observed track number. |
| `track_uuid` | Canonical track this source observation resolves to. |
| `uuid` | Stable catalog-track observation identifier. |
| `year` | Source-observed release year. |

#### `catalog_playlists`

| Field | Description |
| --- | --- |
| `catalog_uuid` | Catalog that owns this playlist node. |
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

### Beat grids

`beats.beats_json` holds an analysis's beat grid as a compact JSON array of `[beat_number, tempo, time_ms]` integer triples, in time order. `beat_number` is the beat's position in its bar (1 is the downbeat), `tempo` is BPM multiplied by 100, and `time_ms` is the beat's time from the start of the audio in milliseconds. An empty grid is `[]`.

### File matching key

`catalog_tracks.file_match_key` identifies observations that may be the same file. The version 1 key is `[1, artist, album, title, extension]`, stored as compact JSON in a `TEXT` column with an array validation constraint and a nonunique index.

Metadata uses Unicode NFC normalization and trims surrounding whitespace; case, punctuation, and internal whitespace remain significant. Extension is lowercase without the leading dot, taken from the observed filename or, when no filename is supplied, the observed path. Filenames and paths otherwise do not participate.

All three metadata fields and an extension are required. Incomplete metadata produces a NULL key; no placeholders or filename title fallbacks are used. Equal keys identify candidates across source paths and catalogs; a writer that matches automatically should also require equal positive `file_size` values. Canonical tracks do not store a matching key.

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
- `activities`: Planned, applied, and undone catalog workflow operations.
- `activity_changes`: Row-level changes recorded for workflow audit and undo.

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
  table_activities["activities"]
  table_activity_changes["activity_changes"]

  table_activity_changes -->|"activity_uuid"| table_activities
  table_albums -->|"artist_id"| table_artists
  table_analyses -->|"track_uuid"| table_tracks
  table_analysis_files -->|"analysis_id"| table_analyses
  table_artwork_files -->|"track_uuid"| table_tracks
  table_beats -->|"analysis_id"| table_analyses
  table_catalog_files -->|"catalog_uuid"| table_catalogs
  table_catalog_playlist_tracks -->|"catalog_uuid, playlist_uuid"| table_catalog_playlists
  table_catalog_playlist_tracks -->|"catalog_uuid, catalog_track_uuid"| table_catalog_tracks
  table_catalog_playlists -->|"catalog_uuid, parent_uuid"| table_catalog_playlists
  table_catalog_playlists -->|"catalog_uuid"| table_catalogs
  table_catalog_tracks -->|"catalog_uuid"| table_catalogs
  table_catalog_tracks -->|"track_uuid"| table_tracks
  table_cues -->|"analysis_id"| table_analyses
  table_phrases -->|"analysis_id"| table_analyses
  table_tracks -->|"album_id"| table_albums
  table_tracks -->|"artist_id; composer_id; original_artist_id; remixer_id"| table_artists
  table_vbr_info -->|"analysis_id"| table_analyses
  table_waveforms -->|"analysis_id"| table_analyses
```

- `activity_changes.activity_uuid` -> `activities.uuid`
- `albums.artist_id` -> `artists.id`
- `analyses.track_uuid` -> `tracks.uuid`
- `analysis_files.analysis_id` -> `analyses.id`
- `artwork_files.track_uuid` -> `tracks.uuid`
- `beats.analysis_id` -> `analyses.id`
- `catalog_files.catalog_uuid` -> `catalogs.uuid`
- `catalog_playlist_tracks.catalog_uuid, catalog_track_uuid` -> `catalog_tracks.catalog_uuid, uuid`
- `catalog_playlist_tracks.catalog_uuid, playlist_uuid` -> `catalog_playlists.catalog_uuid, uuid`
- `catalog_playlists.catalog_uuid` -> `catalogs.uuid`
- `catalog_playlists.catalog_uuid, parent_uuid` -> `catalog_playlists.catalog_uuid, uuid`
- `catalog_tracks.catalog_uuid` -> `catalogs.uuid`
- `catalog_tracks.track_uuid` -> `tracks.uuid`
- `cues.analysis_id` -> `analyses.id`
- `phrases.analysis_id` -> `analyses.id`
- `tracks.album_id` -> `albums.id`
- `tracks.artist_id` -> `artists.id`
- `tracks.composer_id` -> `artists.id`
- `tracks.original_artist_id` -> `artists.id`
- `tracks.remixer_id` -> `artists.id`
- `vbr_info.analysis_id` -> `analyses.id`
- `waveforms.analysis_id` -> `analyses.id`

## Related Reading

- [xkcd 927: Standards](https://xkcd.com/927/)
