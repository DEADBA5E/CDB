# CDB Specification

## Rationale

AlphaTheta (Pioneer), Algoriddim, and Native Instruments lock up DJ music libraries in proprietary formats like [OneLibrary](https://alphatheta.com/en/onelibrary/).

CDB keeps track metadata, beat grids, cues, phrases, waveforms, artwork, and source observations together in an inspectable SQLite file, independently of audio tags and device-specific databases. It is an open format for catalogs of DJ music that any tool can read and write.

## Version

This specification is version 2.3. A file has a major version in SQLite `PRAGMA user_version`, here 2, and a minor version, the highest `minor` in its `schema_versions` table. A file without that table has minor version 0.

A minor version only adds to the schema, so a program made for any version 2 reads and writes every version 2 file. Another major version can change anything, so programs refuse the ones they don't know.

The schema of version 2.0 is [`v2/migrations/00_base.sql`](../v2/migrations/00_base.sql), and each file after it makes the next minor version. [versions.md](versions.md) has the rules, and how to read, write and upgrade files without the Go package.

### Version 1

Version 1 is the schema in [`v1/schema.sql`](../v1/schema.sql), which [deadcatalog](https://github.com/nzoschke/deadcatalog) 0.4 to 0.9 and [DEADCA7](https://github.com/csquared/deadca7) wrote. The Go package `v1` reads these files with queries of their own and never changes them, so it rejects one that SQLite must first repair after an interrupted write.

`cdb migrate -o NEW.cdb OLD.cdb` makes a version 2 copy with [`migrate/v1_to_v2.sql`](../migrate/v1_to_v2.sql). In the copy:

- Artists, albums and catalog files, which have integer IDs in version 1, get new UUIDs, and so does the main catalog, whose UUID was `main`.
- An analysis has no tempo, key or loudness of its own.
- Beat times are whole milliseconds.
- `tracks.file_path` can be absolute, and a source observation without a path has its track's.
- `activity_changes` is empty, since its rows held version 1 column names and integer IDs.

Files with other schemas that are marked version 1 or 2, from before deadcatalog 0.4 or CDB 0.4, are rejected.

## Engine

CDB files are [SQLite](https://sqlite.org/) databases. SQLite is broadly available, easy to inspect, and supported by most programming languages and operating systems. Writers enable foreign keys on every connection.

Timestamp columns end in `_at` and are declared `DATETIME`. They hold UTC [RFC 3339](https://www.rfc-editor.org/rfc/rfc3339) text with millisecond precision, such as `2026-11-29T12:00:00.000Z`, the format SQLite's `strftime('%Y-%m-%dT%H:%M:%fZ')` writes, so they sort as text. A date without a time, such as a release date, is midnight UTC on that day.

Tempos are integers named `bpm_100`: BPM multiplied by 100, so 128.5 BPM is `12850`. Keys are [Camelot](https://mixedinkey.com/camelot-wheel/) values, `1A` to `12B`.

Ratings are out of 100: 20 for each star, and 10 for half a one. NULL or 0 is unrated. Write nothing from 1 to 9: libraries from CDB 0.6 and earlier have 1 to 5 there for whole stars, so read those as stars. Programs and formats without half stars, such as rekordbox, count half a star as a whole one, as `Stars` does in Go.

Store the finest value a source gives, and round it only for what can't hold it.

Programs that show or export a track use the tempo and key of its selected analysis, and those in `tracks` only where that analysis has none or there is no analysis. In Go, `Track.Analyzed` does this.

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

The libraries of other DJ software are imported by the same rules, whichever it is. Each becomes one catalog, whose `source_uri` is the file it was read from. Unknown numbers are NULL, not 0. `file_path` is relative wherever the file is in the content root, in `tracks` and `catalog_tracks` alike. Artists whose names differ only in case or Unicode normal form are one artist. Entries of a playlist are numbered from 1.

Repeated playlist membership is intentional: position, not track identity, identifies an entry. Several source observations can share one canonical track.

## Schema

<!-- schema: generated from migrations by `go test ./v2 -run TestSpec -update` -->

```mermaid
flowchart TB
  catalog_files -->|"catalog_uuid"| catalogs
  albums -->|"artist_uuid"| artists
  tracks -->|"album_uuid"| albums
  tracks -->|"artist_uuid; composer_uuid; original_artist_uuid; remixer_uuid"| artists
  artwork_files -->|"track_uuid"| tracks
  analyses -->|"track_uuid"| tracks
  analysis_files -->|"analysis_uuid"| analyses
  beats -->|"analysis_uuid"| analyses
  cues -->|"analysis_uuid"| analyses
  phrases -->|"analysis_uuid"| analyses
  vbr_info -->|"analysis_uuid"| analyses
  waveforms -->|"analysis_uuid"| analyses
  catalog_tracks -->|"catalog_uuid"| catalogs
  catalog_tracks -->|"track_uuid"| tracks
  catalog_playlists -->|"catalog_uuid, parent_uuid"| catalog_playlists
  catalog_playlists -->|"catalog_uuid"| catalogs
  catalog_playlist_tracks -->|"catalog_uuid, playlist_uuid"| catalog_playlists
  catalog_playlist_tracks -->|"catalog_uuid, catalog_track_uuid"| catalog_tracks
  activity_changes -->|"activity_uuid"| activities
```

### `catalogs`

The file itself, as the main catalog, and each source it was built from.

| Field | Type | Description |
| --- | --- | --- |
| `created_at` | DATETIME | When the catalog was created. |
| `kind` | TEXT, required | main for the file itself, else the source type, such as folder, file or onelibrary. |
| `name` | TEXT | Catalog name. |
| `source_audio_path` | TEXT | Audio file a track-local source describes. |
| `source_audio_sha256` | TEXT | SHA-256 hash of that audio file. |
| `source_uri` | TEXT | Where the source came from; unique within the file. |
| `updated_at` | DATETIME | When the catalog was last updated. |
| `uuid` | TEXT, primary key | Catalog identifier. |

### `catalog_files`

Snapshots of the original database files of a source.

| Field | Type | Description |
| --- | --- | --- |
| `catalog_uuid` | TEXT, required | Catalog the file came from. |
| `data` | BLOB, required | File contents. |
| `imported_at` | DATETIME | When the file was captured. |
| `kind` | TEXT, required | Source file type, such as pdb. |
| `path` | TEXT, required | Path of the file in the source. |
| `sha256` | TEXT, required | SHA-256 hash of data. |
| `size_bytes` | INTEGER, required | Size of data in bytes. |
| `uuid` | TEXT, primary key | File snapshot identifier. |

### `artists`

Artist names used by tracks and albums.

| Field | Type | Description |
| --- | --- | --- |
| `name` | TEXT | Artist name. |
| `uuid` | TEXT, primary key | Artist identifier. |

### `albums`

Albums and their artists.

| Field | Type | Description |
| --- | --- | --- |
| `artist_uuid` | TEXT | Album artist, when known. |
| `name` | TEXT | Album name. |
| `uuid` | TEXT, primary key | Album identifier. |

### `tracks`

Canonical tracks, shared by every source that has them.

| Field | Type | Description |
| --- | --- | --- |
| `added_at` | DATETIME | When the source added the track. |
| `album_uuid` | TEXT | Album for the track, when known. |
| `artist_uuid` | TEXT | Primary artist for the track, when known. |
| `bitrate` | INTEGER | Audio bitrate in kbps. |
| `bpm_100` | INTEGER | Tempo from the file or its source: BPM multiplied by 100. Used when the selected analysis has none. |
| `color` | TEXT | Track color tag. |
| `comment` | TEXT | Freeform track comment tag. |
| `composer_uuid` | TEXT | Composer artist, when known. |
| `disc_number` | INTEGER | Disc number within a multi-disc release. |
| `duration` | INTEGER | Track duration in seconds. |
| `file_name` | TEXT | Basename of file_path. |
| `file_path` | TEXT | Path relative to the content root; does not imply the file exists. |
| `file_size` | INTEGER | Source file size in bytes. |
| `genre` | TEXT | Track genre tag. |
| `isrc` | TEXT | Canonical ISRC, when promoted from source metadata. |
| `key` | TEXT | Camelot key from the file or its source. Used when the selected analysis has none. |
| `mix_name` | TEXT | Mix, subtitle, or version tag. |
| `original_artist_uuid` | TEXT | Original artist, when known. |
| `play_count` | INTEGER | Source play count. |
| `rating` | INTEGER | Source rating value. |
| `record_label` | TEXT | Track record label tag. |
| `released_at` | DATETIME | Release date tag. |
| `remixer_uuid` | TEXT | Remixer artist, when known. |
| `sample_depth` | INTEGER | Audio sample depth in bits. |
| `sample_rate` | INTEGER | Audio sample rate in hertz. |
| `title` | TEXT | Track title. |
| `track_number` | INTEGER | Track number within the release. |
| `uuid` | TEXT, primary key | Stable canonical track identifier. |
| `year` | INTEGER | Release year. |
| `track_count` | INTEGER | Number of tracks on the disc or release. |
| `disc_count` | INTEGER | Number of discs in the release. |

### `artwork_files`

Artwork for a track, embedded or as a path.

| Field | Type | Description |
| --- | --- | --- |
| `data` | BLOB | Artwork bytes. A cover embedded in an audio file is saved as a JPEG of at most 240 by 240 pixels, or as it is when it can't be decoded; the full one stays in the file. |
| `file_index` | INTEGER, primary key | Source artwork slot or stable ordering index for the track. |
| `kind` | TEXT | Artwork role, such as artwork or thumbnail. |
| `mime` | TEXT | Artwork MIME type. |
| `path` | TEXT | Source artwork file path. |
| `provider` | TEXT | Import provider that produced this artwork row. |
| `sha256` | TEXT | SHA-256 hash of the artwork bytes, when available. |
| `track_uuid` | TEXT, primary key | Canonical track that owns this artwork file. |

### `analyses`

Analysis runs of a track. A track can have several; at most one is selected.

| Field | Type | Description |
| --- | --- | --- |
| `analyzed_at` | DATETIME | When the analysis ran. |
| `audio_path` | TEXT | The audio file the analysis read. |
| `bpm_100` | INTEGER | The analysis's tempo: BPM multiplied by 100. |
| `gain` | REAL | Linear auto gain to reach -10 LUFS, `10^((-10 - lufs) / 20)`, as rekordbox stores it. |
| `key` | TEXT | The analysis's Camelot key. |
| `lufs` | REAL | Integrated loudness in LUFS (EBU R128). |
| `peak` | REAL | Sample peak, where full scale is 1. |
| `phrase_end_beat` | INTEGER | The beat that ends the last phrase in `phrases`. |
| `provider` | TEXT | What produced the analysis, such as `rekordbox` or `deadbea7`. |
| `selected` | INTEGER, required | 1 for the analysis readers should use, else 0. |
| `track_uuid` | TEXT, required | The analyzed track. |
| `uuid` | TEXT, primary key | Analysis identifier. |
| `version` | TEXT | The provider's version. |

### `analysis_files`

Original files of an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the file belongs to. |
| `data` | BLOB | File contents. |
| `kind` | TEXT, primary key | File type, such as DAT, EXT or 2EX for rekordbox ANLZ files. |
| `path` | TEXT | Path of the file in the source. |
| `sha256` | TEXT | SHA-256 hash of data. |

### `beats`

The beat grid of an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the beat grid belongs to. |
| `beats_json` | TEXT, required | JSON array of [beat_number, bpm_100, time_ms, time_us] beats; see Beat grids. |

### `cues`

Cues and loops of an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the cue belongs to. |
| `color_blue` | INTEGER | Blue component of the cue color, 0 to 255. |
| `color_code` | INTEGER | Color of a hot cue: its index in rekordbox's palette, from 1. |
| `color_green` | INTEGER | Green component of the cue color, 0 to 255. |
| `color_id` | INTEGER | Color of a memory cue: 1 to 8, as track colors. |
| `color_red` | INTEGER | Red component of the cue color, 0 to 255. |
| `comment` | TEXT | Cue name or comment. |
| `cue_index` | INTEGER, primary key | Order of the cue within the analysis, from 0. |
| `hot_cue` | INTEGER | 1 to 3 for hot cues A to C and 5 to 9 for D to H, as in rekordbox; null or 0 for a memory cue. |
| `kind` | TEXT | Cue type, such as hot_cue or memory_cue. |
| `list_type` | INTEGER | ANLZ cue list: 0 for memory cues, 1 for hot cues. |
| `loop_denominator` | INTEGER | Denominator of the loop length in beats. |
| `loop_numerator` | INTEGER | Numerator of the loop length in beats. |
| `loop_time_ms` | INTEGER | Loop end in milliseconds from the start of the audio; null when not a loop. |
| `source` | TEXT | Where the cue was read from, such as rekordbox. |
| `time_ms` | INTEGER | Cue position in milliseconds from the start of the audio. |

### `phrases`

Song structure of an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the phrase belongs to. |
| `beat` | INTEGER | Beat the phrase starts on, counted from 1. |
| `index` | INTEGER | Phrase number from the source, as in ANLZ PSSI. |
| `kind` | TEXT | Phrase label, such as intro, up or chorus. |
| `kind_code` | INTEGER | ANLZ phrase kind; its meaning depends on mood_code. |
| `mood` | TEXT | Label for mood_code. |
| `mood_code` | INTEGER | ANLZ track mood: 1 high, 2 mid, 3 low. |
| `phrase_index` | INTEGER, primary key | Order of the phrase within the analysis, from 0. |
| `variant_1` | INTEGER | ANLZ k1 flag, which picks a variant such as Intro 1 or Intro 2. |
| `variant_2` | INTEGER | ANLZ k2 flag. |
| `variant_3` | INTEGER | ANLZ k3 flag. |

### `vbr_info`

Seek table for variable bitrate audio.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the seek table belongs to. |
| `entries` | BLOB | Seek table as big-endian 32-bit integers, as in ANLZ PVBR. |
| `entry_count` | INTEGER | Number of integers in entries. |

### `waveforms`

Waveforms of an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `analysis_uuid` | TEXT, primary key | Analysis the waveform belongs to. |
| `data` | BLOB | Entries of the ANLZ tag, without its header; see Waveforms. |
| `entry_bytes` | INTEGER | Bytes per entry. |
| `entry_count` | INTEGER | Number of entries. |
| `kind` | TEXT | ANLZ tag name, such as PWAV or PWV5; see Waveforms. |
| `rate` | INTEGER | Entries per second for a detail waveform; null or 0 for an overview. |
| `source` | TEXT | File the waveform was read from, such as dat, ext or twoex. |
| `waveform_id` | INTEGER, primary key | Identifies the waveform within the analysis. |
| `data_packed` | BLOB | The entries of data, packed, for a row whose data is null. See Waveforms. |

### `catalog_tracks`

A source's own view of a track. Several can resolve to one canonical track.

| Field | Type | Description |
| --- | --- | --- |
| `added_at` | DATETIME | Source catalog timestamp for when the track was added. |
| `album` | TEXT | Source-observed album name. |
| `album_artist` | TEXT | Source-observed album artist name. |
| `artist` | TEXT | Source-observed track artist name. |
| `audio_fingerprint` | TEXT | Optional decoded-audio fingerprint captured from the source observation, such as `flac-md5:` and the MD5 in a FLAC file's header. |
| `audio_sha256` | TEXT | Optional decoded-audio hash captured from the source observation. |
| `bitrate` | INTEGER | Source-observed audio bitrate in kbps. |
| `bpm_100` | INTEGER | Source-observed tempo: BPM multiplied by 100. |
| `catalog_uuid` | TEXT, required | Catalog that observed this track. |
| `color` | TEXT | Source-observed color label. |
| `comment` | TEXT | Source-observed track comment. |
| `composer` | TEXT | Source-observed composer name. |
| `disc_number` | INTEGER | Source-observed disc number. |
| `duration` | INTEGER | Source-observed duration in seconds. |
| `external_ids` | TEXT | Provider-specific source identifiers as a JSON object. |
| `file_name` | TEXT | Source-observed audio file name. |
| `file_path` | TEXT | Source-observed audio file path. |
| `file_sha256` | TEXT | Optional container file hash captured from the source observation. |
| `file_size` | INTEGER | Source-observed audio file size in bytes. |
| `file_uri` | TEXT | Source file URI as observed in the catalog; NULL when none was observed or, in a folder or file catalog, when the file was gone at the last import. |
| `genre` | TEXT | Source-observed genre. |
| `isrc` | TEXT | Source-observed ISRC, when available. |
| `key` | TEXT | Source-observed Camelot key. |
| `mix_name` | TEXT | Source-observed mix or version name. |
| `observed_at` | DATETIME | When this catalog observation was captured. It stays the same when a file changed but its audio didn't. An analysis older than its file's observation is out of date. |
| `original_artist` | TEXT | Source-observed original artist name. |
| `play_count` | INTEGER | Source-observed play count. |
| `provider` | TEXT, required | Import provider that produced this observation. |
| `rating` | INTEGER | Source-observed rating. |
| `record_label` | TEXT | Source-observed record label. |
| `released_at` | DATETIME | Source-observed release date. |
| `remixer` | TEXT | Source-observed remixer name. |
| `sample_depth` | INTEGER | Source-observed audio sample depth. |
| `sample_rate` | INTEGER | Source-observed audio sample rate. |
| `title` | TEXT | Source-observed track title. |
| `track_number` | INTEGER | Source-observed track number. |
| `track_uuid` | TEXT, required | Canonical track this source observation resolves to. |
| `uuid` | TEXT, primary key | Stable catalog-track observation identifier. |
| `year` | INTEGER | Source-observed release year. |
| `track_count` | INTEGER | Source-observed number of tracks on the disc or release. |
| `disc_count` | INTEGER | Source-observed number of discs in the release. |

### `catalog_playlists`

Playlists and folders of a source.

| Field | Type | Description |
| --- | --- | --- |
| `catalog_uuid` | TEXT, required | Catalog that owns this playlist node. |
| `file_modified_at` | DATETIME | Modification time of the playlist's file when its entries were last read or written. |
| `file_path` | TEXT | The .m3u or .m3u8 file the playlist came from, relative to the catalog's source; NULL when it didn't come from a file. |
| `kind` | TEXT, required | Node type, either folder or playlist. |
| `name` | TEXT, required | Playlist or folder name. |
| `parent_uuid` | TEXT | Parent folder in the same catalog, when nested. |
| `position` | INTEGER, required | Sort position within the parent folder. |
| `uuid` | TEXT, primary key | Stable playlist or folder identifier. |

### `catalog_playlist_tracks`

Ordered entries of a playlist. A track can appear more than once.

| Field | Type | Description |
| --- | --- | --- |
| `catalog_track_uuid` | TEXT, required | Observed catalog track included in the playlist. |
| `catalog_uuid` | TEXT, required | Catalog that owns both the playlist and observed track. |
| `playlist_uuid` | TEXT, primary key | Playlist that contains this entry. |
| `position` | INTEGER, primary key | Sort position inside the playlist. |

### `activities`

History of the operations tools ran on the library, such as an import or an analysis.

| Field | Type | Description |
| --- | --- | --- |
| `applied_at` | DATETIME | When the operation was applied. |
| `artifact_uri` | TEXT | File or folder the operation wrote outside the library, when there is one. |
| `created_at` | DATETIME, required | When the operation was planned. |
| `dest_json` | TEXT, required | What the operation changed, as a JSON object with kind, uri and uuid. |
| `error` | TEXT | Why the operation failed. |
| `operation` | TEXT, required | Type of operation, such as add, update or join. |
| `options_json` | TEXT | Options the operation ran with, as a JSON object, such as {"action":"analyze"}. |
| `src_json` | TEXT, required | What the operation read from, as a JSON array of objects like dest_json. |
| `status` | TEXT, required | State of the operation: planned, running, applied, undone or failed. |
| `summary_json` | TEXT, required | Counts of the rows changed, as a JSON object. |
| `undone_at` | DATETIME | When the operation was undone. |
| `uuid` | TEXT, primary key | Activity identifier. |

### `activity_changes`

Rows an activity changed, in order.

| Field | Type | Description |
| --- | --- | --- |
| `action` | TEXT, required | What happened to the row, such as insert, update or delete. |
| `activity_uuid` | TEXT, primary key | Activity that made the change. |
| `after_json` | TEXT | The row after an update, as a JSON object; null for an insert. |
| `before_json` | TEXT | Values an update or delete replaced, as a JSON object. |
| `change_index` | INTEGER, primary key | Order of the change within the activity, from 0. |
| `key_json` | TEXT | Primary key of the row, as a JSON object of column names and values. |
| `table_name` | TEXT | Table of the row. |

### `schema_versions`

Minor versions applied to the file. A file without this table is version 2.0.

| Field | Type | Description |
| --- | --- | --- |
| `applied_at` | DATETIME, required | When the migration was applied. |
| `minor` | INTEGER, primary key | Minor version, the number of the migration file. |

<!-- /schema -->

## Activities

`activities` and `activity_changes` are the history of what tools did to a library. An insert records only the row's key; an update or delete also records the values it replaced. To undo an activity, go through its changes from last to first: delete the rows it inserted, and put back the values it updated or deleted. Then set `status` to `undone` and `undone_at` to the current time. Tools may write activities but don't have to, so a library's history can have gaps.

## Playlist files

The library owns the order of a playlist that came from a file. An import takes the file's entries only when its modification time differs from `file_modified_at`, so a library's own order lasts until someone edits the file. A tool that writes the file records its new modification time.

## Beat grids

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

## Waveforms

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

### Packed waveforms

A row holds its entries either as they are in `data`, or packed in `data_packed` with `data` null. Writers may write either; the Go package packs every row it writes of 64 bytes or more, below which packing saves nothing, and `cdb pack` packs the rows of a file that aren't packed yet. A writer that packs a row sets `data` to null. Readers use `data` when it isn't null, else `data_packed`: a program that doesn't know `data_packed` may have written `data` since. Packing is lossless and makes waveforms about 1.8 times smaller.

To unpack `data_packed` into the entries:

1. Decompress it: it is one or more [zstd](https://www.rfc-editor.org/rfc/rfc8878) frames one after another, and what they decompress to, joined in order, is the stream, as many bytes as the entries. Frame checksums are optional; verify one when a frame has it. A frame may leave out its content size, but readers may reject such a frame, so writers declare it.
2. Undo the delta: replace each byte of the stream, from the second on, with its sum with the byte before it, modulo 256.
3. Undo the transpose: let `w` be `entry_bytes`, or 1 when it is null or below 1, `n` the length of the stream and `m` the number of whole entries, `n / w` rounded down. Byte `j` of entry `i`, for `i` below `m` and `j` below `w`, is at position `j * m + i` of the stream. The last `n - m * w` bytes of the stream end the entries as they are.
4. Check the length: when the row has both `entry_bytes` and `entry_count`, the entries are `w * entry_count` bytes, with `w` as above, so an `entry_bytes` of 0 counts as 1. A reader rejects a packed row whose entries are another length, and a writer leaves such a row in `data`.

Writers may cut the stream into frames anywhere. The Go package writes what reads fastest, and is a good choice for other writers: a frame for each plane when a plane has 8 KiB or more, else one frame for the whole stream; a run longer than 128 KiB cut into equal frames of at most 128 KiB; each frame single-segment, so it declares its content size, and with a checksum. Readers reject a blob of more than `n / 64 + min(w, n / 8192) + 8` frames, with `n` the length of the stream and `w` the entry size, at least 1 and at most `n`, so writers stay under that.

```python
import subprocess

def unpack(packed, entry_bytes):
    s = bytearray(subprocess.run(["zstd", "-dc"], input=packed, capture_output=True, check=True).stdout)
    for i in range(1, len(s)):
        s[i] = (s[i] + s[i - 1]) & 0xFF
    w = max(entry_bytes or 1, 1)
    m = len(s) // w
    out = bytearray(len(s))
    for i in range(m):
        for j in range(w):
            out[i * w + j] = s[j * m + i]
    out[m * w:] = s[m * w:]
    return bytes(out)
```

## Related Reading

- [xkcd 927: Standards](https://xkcd.com/927/)
