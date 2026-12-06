# CDB schema v1

CDB is a SQLite file. The schema is [migrations/00001_schema.sql](../migrations/00001_schema.sql), and its generated contract is [contract/db.sql](../contract/db.sql). Go code reads and writes it through the sqlc models in package `cdb` (`Track`, `Catalog`, `CatalogTrack`, `Analysis`, …), and moves whole libraries with `cdb.Load` and `cdb.Save` (`cdb.Library`).

It's a fresh v1 based on deadcatalog's catalog schema 2 ([nzoschke/deadcatalog#127](https://github.com/nzoschke/deadcatalog/pull/127)). It keeps that schema's rules:

- Every table is keyed by a random UUIDv7 (`cdb.NewID`), or by its parent's UUID. There are no local integer IDs.
- Every key column is `NOT NULL`.
- Rows keep insertion order, and readers order by `rowid`.

It differs from schema 2 in four ways:

- Each source row is a thin link (`catalog_tracks`) instead of a full copy of the track's metadata.
- Near duplicates and replacements are explicit links between tracks (`track_links`).
- Artists and albums are optional entities next to the names stored on the track.
- The activity log and `catalog_files` are gone.

## Model

- **A track is one recording:** one row per distinct audio, holding the canonical metadata.
- **A catalog is one source:** a USB export, a rekordbox or Serato library, a folder.
- **Each row a source has is one `catalog_tracks` row** pointing at a track, keyed by the source's own ID (`UNIQUE (catalog_uuid, source_id)`). It records the file the source saw (`path`, `file_size`, `file_sha256`), and in `ext.<kind>` whatever the source says that the track doesn't.

| Case | How CDB records it | Undo |
| --- | --- | --- |
| Exact duplicate (same audio, in two sources or twice in one) | Several `catalog_tracks` rows point at one track. `cdb.Merge(from, into)` re-points sources, playlist items, analyses, cues, assets and links, then deletes `from`. The duplicate's analyses lose their selection only if `into` already has a selected one; an analysis whose assets clash with `into`'s (the same device imported twice) is dropped, and its cues move to the kept analysis. A cue that fills a slot `into` already has (the same hot cue letter, or a memory cue with the same start and end) is dropped, and hot cue bank entries move to the kept cue. Merges that would make a track replace itself fail. | Re-point the source row back to a new track. Nothing is lost, because each source's values live on its own row. |
| Near duplicate (radio edit vs extended, a remaster) | Two tracks joined by `track_links` with kind `version` | `cdb.Unlink` |
| Replacement (FLAC upgrade, a fixed rip) | `cdb.Link(replaces, new, old)`. Playlists keep the old track; readers and exporters follow the link to the newest track (`Library.Resolve`). The old track keeps its sources for history. | `cdb.Unlink` |

Finding candidates is code, not schema. `ListDuplicateFiles` groups source rows by file hash. `onelib.Import` hashes each audio file it finds and auto-merges only on an exact hash match with a track from another catalog. Other signals (path and size, ISRC, an audio fingerprint stored as an analysis asset) are left to tools, and their decisions are just a merge or a link.

## Tables

| Table | Key | What it holds |
| --- | --- | --- |
| `tracks` | `uuid` | Canonical metadata and file location. `tempo` is BPM × 100, `duration` is in seconds, `key` is Camelot (`1A`–`12B`, enforced by a CHECK), and `file_path` is relative to the library root. Display names (`artist`, `album`, `remixer`, …) are stored inline; `album_uuid` optionally links an album entity. |
| `artists`, `albums` | `uuid` | Optional identities, with richer metadata (MusicBrainz IDs, images) in `ext`. An album has an optional `artist_uuid`. |
| `track_artists` | `(track_uuid, role, position)` | Credits linking tracks to artist entities. `role` is `artist`, `remixer`, `original_artist`, `composer`, `lyricist` or any other credit. |
| `track_links` | `(track_uuid, other_uuid, kind)` | `version` (near duplicates) or `replaces` (`track_uuid` supersedes `other_uuid`) |
| `catalogs` | `uuid` | A source: `kind` (`onelibrary`, …), `name`, `uri`, and source-level data in `ext` |
| `catalog_tracks` | `uuid`, unique `(catalog_uuid, source_id)` | One source row: the source's ID, the file it saw, its leftovers in `ext`, and the track it points at |
| `analyses` | `uuid` → `track_uuid` | One run of one engine (`rekordbox`, `bea7`, …) on a track, with its scalar results (`tempo`, Camelot `key`, `lufs`, `peak`). A track can have any number of analyses; at most one has `selected = 1`. |
| `cues` | `uuid` → `track_uuid` | Hot cues, memory cues and loops, in µs. `analysis_uuid` is set for cues an engine generated. `kind` is `memory` or a hot cue slot, `hot_a` to `hot_h`. |
| `assets` | `uuid`, unique `(track_uuid, path)` | Files that belong to a track, or to the library when `track_uuid` is NULL: artwork, ANLZ files, beat grids, waveforms, shaders, visualizer JS. `analysis_uuid` links engine output to its analysis, and `data` is NULL when the file lives only at `path`. |
| `playlists` | `uuid` → `parent_uuid` | Ordered trees. `kind` is `playlist`, `history`, `tag` or `hotcues`; `folder` marks inner nodes. `catalog_uuid` is the source the playlist came from, or NULL for the library's own. |
| `playlist_items` | `(playlist_uuid, position)` | Points at either a track (`track_uuid`) or a cue (`cue_uuid`), never both |
| `meta` | `key` | Library-level JSON values |

`ext` is a JSON object keyed by namespace, on most tables. Each importer or engine owns a namespace: `onelibrary`, `bea7`, and later `serato` or `traktor`. Columns hold values every tool understands; `ext` holds the rest without a schema change.

## Extensibility

**Sidecars.** A sidecar is a CDB file with exactly one track, its artist and album entities, analyses, cues and assets, stored next to the audio as `<audio>.cdb` (`cdb.SidecarPath`). Because sidecars use the library schema, any tool that opens a library can open a sidecar. `cdb.WriteSidecar` copies a track out of a library. `cdb.ReadSidecar` merges one back: it upserts the track and its entities by UUID, replaces the track's credits, analyses, cues and assets with the sidecar's, and leaves catalogs and playlists alone. Analysis tools can write only sidecars, and a library can pick them up later.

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

OneLibrary (`PIONEER/rekordbox/exportLibrary.db`) is a SQLCipher 4 database: 4096-byte pages, 80 reserved bytes, and the key every rekordbox install shares. `onelib.Decrypt` and `onelib.Encrypt` handle it in pure Go, so CDB needs no cgo.

`onelib.Import` reads a device into a new `onelibrary` catalog. `onelib.Export(catalog)` writes that catalog back. `onelib.Export("")` writes the whole library with its own playlists. Its 22 tables map to CDB like this:

| OneLibrary | CDB |
| --- | --- |
| `content` | A `tracks` row and a `catalog_tracks` row (`source_id` = `content_id`). `bpmx100` → `tempo`, `length` → `duration`, `subtitle` → `mix_name`, `djComment` → `comment`, `djPlayCount` → `play_count`, `releaseYear` → `year`, `bitDepth` → `sample_depth`, `samplingRate` → `sample_rate`, `dateCreated`/`dateAdded` → `created_at`/`added_at`, `path` → `file_path` (without the leading `/`). `fileName` and `fileType` are derived from the path. |
| `artist`, `album` | `artists` and `albums` entities, with names copied onto the track. `artist_id_*` columns become `track_artists` credits; `album_id` becomes `album_uuid`. |
| `content.analysisDataFilePath` and the ANLZ files | a selected `analyses` row with engine `rekordbox` (tempo and key), plus its `.DAT`, `.EXT` and `.2EX` files as `anlz` assets |
| `content.image_id`, `image` and the artwork files | `artwork` and `artwork.thumb` assets (`b1.jpg`, `b1_m.jpg`) |
| `genre`, `label`, `key`, `color` | names on `tracks`; key names become Camelot |
| `cue` | `cues`. `kind` 0, 1, 2, 3, 5–9 → `memory`, `hot_a`–`hot_h` (rekordbox skips 4). `inUsec`/`outUsec` → `start_us`/`end_us`, `colorTableIndex` → `color`, `cueComment` → `comment`, `isActiveLoop` → `active_loop`, `beatLoop*` → `loop_*`. The frame and MPEG offsets go in `ext`. |
| `playlist`, `history`, `myTag`, `hotCueBankList` | catalog `playlists` with `kind` `playlist`, `history`, `tag`, `hotcues`. `attribute` → `folder`, `sequenceNo` → `position`, and parent `0` becomes NULL. |
| `playlist_content`, `history_content`, `myTag_content`, `hotCueBankList_cue` | `playlist_items`. `myTag_content` has no `sequenceNo`, so its position is its order. |
| `property`, `menuItem`, `category`, `sort`, `recommendedLike`, the other name tables, the schema DDL, and any table a later OneLibrary adds | the catalog's `ext.onelibrary`, verbatim, with the order of the catalog's artist and album entities. `recommendedLike` content IDs become track UUIDs, and `property.numberOfContents` is recomputed on export. |

### Row-for-row round trip

`onelib.ToCDB` and `onelib.FromCDB` are inverses on everything OneLibrary can hold:

1. The importer translates each row into CDB columns.
2. It runs the exporter on the result.
3. For each `content`, `artist`, `album`, `cue` and playlist-family row, it compares the exported row with the source row, column by column. The source values that differ are stored in `ext.onelibrary` on the row's CDB counterpart: `catalog_tracks` for `content`, then `artists`, `albums`, `cues` and `playlists`. That includes columns CDB has no place for (`masterDbId`, `contentLink`, `analysedBits`, …), IDs the exporter wouldn't assign (such as `myTag`'s random IDs), and NULL-versus-0 quirks.
4. The exporter applies those values last.

Because a source's leftovers live on its `catalog_tracks` row, the canonical track stays clean, and each catalog exports as it came in. That holds unless the canonical track was edited, merged or replaced since; then the export reflects the change. A row with no stored ID gets the ID of its 1-based position, so only IDs out of sequence are stored.

`TestWired` imports `testdata/wired` (a rekordbox USB export: one track, two playlists, 28 tags, artwork and ANLZ files) and exports the catalog again. It checks that the schema, every row of every table, and the artwork and ANLZ files are identical. `testdata/wired.golden.json` is the CDB the import produces, with UUIDs replaced by placeholders; review its diff when the translation changes. `TestNative` covers the other direction, from a library created in CDB. `TestCatalogs` covers de-duplication across two imports and following a replacement on export.

CDB data that OneLibrary has no place for (other engines' analyses, cues from them, shaders) stays in CDB and sidecars. Export copies the asset files, but the device database doesn't reference them.

## Not in v1

- `export.pdb`/`exportExt.pdb` (DeviceSQL) and the `.sync` files. They're kept in the fixture for later.
- Parsing ANLZ tags into `beats`, `phrase` and `waveform` assets. That will come from BEA7, which already parses them.
- Refreshing a catalog in place. Importing the same device again makes a new catalog, which auto-merges onto existing tracks by file hash.
- The activity log. Merges and links are small, reversible pointer changes instead.
