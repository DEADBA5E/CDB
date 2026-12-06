# CDB schema v1

CDB is a SQLite file. The schema is [migrations/00001_schema.sql](../migrations/00001_schema.sql), and its generated contract is [contract/db.sql](../contract/db.sql). Go code reads and writes it through the sqlc models in package `cdb` (`Track`, `Analysis`, `Cue`, `Asset`, `Playlist`, `PlaylistItem`, `Meta`), and moves whole libraries with `cdb.Load` and `cdb.Save` (`cdb.Library`).

It's a fresh v1 based on deadcatalog's catalog schema 2 ([nzoschke/deadcatalog#127](https://github.com/nzoschke/deadcatalog/pull/127)). It keeps that schema's rules:

- Every table is keyed by a random UUIDv7 (`cdb.NewID`), or by its parent's UUID. There are no local integer IDs, and importing the same source twice gives new UUIDs.
- Artist, album, genre, label, key and color names are stored on the track. There are no name tables.
- Every key column is `NOT NULL`.
- Rows keep insertion order, and readers order by `rowid`.

It drops the multi-catalog parts of schema 2: `catalogs`, `catalog_files`, `catalog_tracks`, `catalog_playlists` and the `activities` audit log. Source identity and provenance go in `ext` instead (see below). Playlists, history, tags and hot cue banks share one table pair. Analysis output and track files share one `assets` table.

## Tables

| Table | Key | What it holds |
| --- | --- | --- |
| `tracks` | `uuid` | Track metadata and file location. `tempo` is BPM × 100, `duration` is in seconds, `key` is Camelot (`1A`–`12B`, enforced by a CHECK), and `file_path` is relative to the library root. |
| `analyses` | `uuid` → `track_uuid` | One run of one engine (`rekordbox`, `bea7`, …) on a track, with its scalar results (`tempo`, Camelot `key`, `lufs`, `peak`). A track can have any number of analyses; at most one has `selected = 1`. |
| `cues` | `uuid` → `track_uuid` | Hot cues, memory cues and loops, in µs. `analysis_uuid` is set for cues an engine generated. `kind` is `memory` or a hot cue slot, `hot_a` to `hot_h`. |
| `assets` | `uuid`, unique `(track_uuid, path)` | Files that belong to a track, or to the library when `track_uuid` is NULL: artwork, ANLZ files, beat grids, waveforms, shaders, visualizer JS. `kind` says what the file is, `analysis_uuid` links engine output to its analysis, and `data` is NULL when the file lives only at `path`. |
| `playlists` | `uuid` → `parent_uuid` | Ordered trees. `kind` is `playlist`, `history`, `tag` or `hotcues`; `folder` marks inner nodes (for tags, the categories). |
| `playlist_items` | `(playlist_uuid, position)` | Points at either a track (`track_uuid`) or a cue (`cue_uuid`), never both. |
| `meta` | `key` | Library-level JSON values, such as the OneLibrary schema and device settings tables, kept verbatim. |

`ext` is a JSON object keyed by namespace, on tracks, analyses, cues, assets and playlists. Each importer or engine owns a namespace: `onelibrary`, `bea7`, and later `serato` or `traktor`. Columns hold values every tool understands; `ext` holds the rest without a schema change.

## Extensibility

**Sidecars.** A sidecar is a CDB file with exactly one track, its analyses, cues and assets, stored next to the audio as `<audio>.cdb` (`cdb.SidecarPath`). Because sidecars use the library schema, any tool that opens a library can open a sidecar. `cdb.WriteSidecar` copies a track out of a library. `cdb.ReadSidecar` merges one back: it upserts the track by UUID, replaces the track's analyses, cues and assets with the sidecar's, and leaves playlists alone. Analysis tools can write only sidecars, and a library can pick them up later.

**Analysis engines.** Each engine run is one `analyses` row: an engine name, a version, its scalar results, and engine-specific values in `ext.<engine>`. Bulky output goes in `assets` rows linked by `analysis_uuid`. Asset kinds are constants in `library.go`:

| kind | Content |
| --- | --- |
| `anlz` | rekordbox ANLZ files (`.DAT`, `.EXT`, `.2EX`), byte for byte |
| `beats` | JSON `[[beat in bar, BPM×100, ms, µs], …]`, BEA7's `beats` |
| `phrase` | JSON `{"mood", "end_beat", "entries": [{"beat", "kind"}]}`, BEA7's `phrase` |
| `waveform` | one raw ANLZ waveform tag; the tag name is the file name, such as `pwv5` |
| `artwork`, `artwork.thumb` | cover art and its thumbnail |
| `shader`, `visualizer` | GLSL shaders and JS visualizer data |

Selecting a different analysis (`SelectAnalysis`) changes which engine's output an exporter uses, without deleting the others.

**Assets.** Any file can hang off a track, keyed by its path relative to the library root. Exporters copy every asset that has `data` into the device tree, so shaders and visualizer data travel with the library.

## Keys and cue kinds

`keys.go` converts keys and cue kinds:

- `KeyFromName` and `KeyName` convert rekordbox key names (`Dm`, `F#m`, `Bb`; sharps and flats both parse) to and from Camelot.
- `KeyFromRekordboxCode` and `RekordboxKeyCode` convert rekordbox and BEA7 key codes (0–11 major and 12–23 minor, counting up from A) to and from Camelot.
- `CueKindFromRekordbox` and `RekordboxCueKind` convert cue kinds to and from rekordbox's numbers.

When a rekordbox value doesn't convert, the importer stores the original in `ext.onelibrary`, so export still matches the source.

## OneLibrary

OneLibrary (`PIONEER/rekordbox/exportLibrary.db`) is a SQLCipher 4 database: 4096-byte pages, 80 reserved bytes, and the key every rekordbox install shares. `onelib.Decrypt` and `onelib.Encrypt` handle it in pure Go, so CDB needs no cgo. Its 22 tables map to CDB like this:

| OneLibrary | CDB |
| --- | --- |
| `content` | `tracks`. Names are resolved through the name tables. `bpmx100` → `tempo`, `length` → `duration`, `subtitle` → `mix_name`, `djComment` → `comment`, `djPlayCount` → `play_count`, `releaseYear` → `year`, `bitDepth` → `sample_depth`, `samplingRate` → `sample_rate`, `dateCreated`/`dateAdded` → `created_at`/`added_at`, `path` → `file_path` (without the leading `/`). `fileName` and `fileType` are derived from the path. |
| `content.analysisDataFilePath` and the ANLZ files | a selected `analyses` row with engine `rekordbox` (tempo and key), plus its `.DAT`, `.EXT` and `.2EX` files as `anlz` assets |
| `content.image_id`, `image` and the artwork files | `artwork` and `artwork.thumb` assets (`b1.jpg`, `b1_m.jpg`) |
| `artist`, `album`, `genre`, `label`, `key`, `color` | names on `tracks` (`album_artist` comes from `album.artist_id`; key names become Camelot) |
| `cue` | `cues`. `kind` 0, 1, 2, 3, 5–9 → `memory`, `hot_a`–`hot_h` (rekordbox skips 4). `inUsec`/`outUsec` → `start_us`/`end_us`, `colorTableIndex` → `color`, `cueComment` → `comment`, `isActiveLoop` → `active_loop`, `beatLoop*` → `loop_*`. The frame and MPEG offsets go in `ext`. |
| `playlist`, `history`, `myTag`, `hotCueBankList` | `playlists` with `kind` `playlist`, `history`, `tag`, `hotcues`. `attribute` → `folder`, `sequenceNo` → `position`, and parent `0` becomes NULL. |
| `playlist_content`, `history_content`, `myTag_content`, `hotCueBankList_cue` | `playlist_items`. `myTag_content` has no `sequenceNo`, so its position is its order. |
| `property`, `menuItem`, `category`, `sort`, `recommendedLike`, the name tables, the schema DDL, and any table a later OneLibrary adds | `meta` key `onelibrary.<table>`, verbatim. `recommendedLike` content IDs become track UUIDs, and `property.numberOfContents` is recomputed on export. |

### Row-for-row round trip

`onelib.ToCDB` and `onelib.FromCDB` are inverses on everything OneLibrary can hold:

1. The importer translates each row into CDB columns.
2. It runs the exporter on the result.
3. For each `content`, `cue` and playlist-family row, it compares the exported row with the source row, column by column. The source values that differ are stored in the row's `ext.onelibrary`. That includes columns CDB has no place for (`masterDbId`, `contentLink`, `analysedBits`, …), IDs the exporter wouldn't assign (such as `myTag`'s random IDs), and NULL-versus-0 quirks.
4. The exporter applies those values last.

The exporter gives a row with no stored ID the ID of its 1-based position, so only IDs out of sequence are stored. Name-table IDs come from the verbatim `meta` copies; new names get the next free ID.

`TestWired` imports `testdata/wired` (a rekordbox USB export: one track, two playlists, 28 tags, artwork and ANLZ files) and exports it again. It checks that the schema, every row of every table, and the artwork and ANLZ files are identical. `testdata/wired.golden.json` is the CDB the import produces; review its diff when the translation changes. `TestNative` covers the other direction: a library created in CDB exports to OneLibrary and imports back to the same track, cues and playlists.

CDB data that OneLibrary has no place for (other engines' analyses, cues from them, shaders) stays in CDB and sidecars. Export copies the asset files, but the device database doesn't reference them.

## Not in v1

- `export.pdb`/`exportExt.pdb` (DeviceSQL) and the `.sync` files. They're kept in the fixture for later.
- Parsing ANLZ tags into `beats`, `phrase` and `waveform` assets. That will come from BEA7, which already parses them.
- Multiple sources per track (deadcatalog's `catalog_tracks` observations) and the activity log. A source's identity goes in `ext.<source>` until a real need shows up.
