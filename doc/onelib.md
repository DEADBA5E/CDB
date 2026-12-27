# OneLibrary

Package `onelib` imports and exports rekordbox's device database, OneLibrary (`PIONEER/rekordbox/exportLibrary.db`), in pure Go. The file is SQLCipher 4 with 4096-byte pages and the key every rekordbox install shares; `onelib.Decrypt` and `onelib.Encrypt` handle it without cgo.

`importer.Import(ctx, db, onelib.Source{Root: root})` reads a device into a new catalog with kind `onelibrary`, in a library that has no tracks yet. `pdb.Source` does the same for the `export.pdb` of older players, with kind `pdb`: `pdb` reads it into the tables below, and the rest is shared. Rows that refer to a missing track or playlist are left out and reported. `onelib.Export(ctx, db, catalog, root)` writes that catalog back as a device, with its artwork and ANLZ files; an empty catalog exports every track with no playlists.

| OneLibrary | CDB |
| --- | --- |
| `content` | A `tracks` row and a `catalog_tracks` row. `content_id` and `masterContentId` go in `external_ids`. Key names become Camelot. Export writes the tempo and key of the selected analysis, or the track's where it has none. |
| `artist`, `album` | `artists`, `albums`. Artists that differ only in case or Unicode normal form become one. |
| `genre`, `label`, `color`, `key` | Names on the track |
| `image` and the artwork files | `artwork_files`: the image at index 0 and its `_m` thumbnail at index 1. A cover from an audio file is exported in both sizes, 80 and 240 pixels. |
| `analysisDataFilePath` and the ANLZ files | A selected `rekordbox` analysis with the track's tempo and key, and its `.DAT`, `.EXT` and `.2EX` files in `analysis_files` |
| `cue`, or the cues in the ANLZ files of a track that has none there | `cues` on that analysis: kind 0 is a `memory_cue`, any other kind a `hot_cue` with that kind in `hot_cue`. Kinds are 1 to 3 for hot cues A to C and 5 to 9 for D to H, also when they come from ANLZ files, which count 1 to 8. Times are stored in milliseconds. `colorTableIndex` is `color_code` for a hot cue and `color_id` for a memory cue. rekordbox leaves the `cue` table empty and keeps cues in the ANLZ files, with their colors. |
| `playlist`, `playlist_content` | `catalog_playlists`, `catalog_playlist_tracks`. Entries are numbered from 1 without gaps. |

## What doesn't round-trip

Cues that the ANLZ files already have aren't written to the `cue` table, so an import reads them from there again. If any cue of a track changed, all of them go in the table, and the ANLZ files stay as they were. Deleting all cues of a track doesn't last: a library that was imported before cues were read from ANLZ files looks the same, so its ANLZ files keep theirs and an import brings them back.

OneLibrary → CDB → OneLibrary keeps every value CDB has a column for, with 0 for an unknown number as rekordbox writes it, and a second import of an export matches the first. Export drops the rest:

- `content`: `masterDbId`, `analysedBits`, `contentLink`, the update counters and `artist_id_lyricist`. `dateCreated` is written as `dateAdded`.
- `cue`: colors other than `colorTableIndex`, sub-millisecond times, frame and MPEG offsets, and `isActiveLoop`.
- `history`, `myTag`, `hotCueBankList` and their items, and `recommendedLike`. An import reports the histories, My Tags and hot cue banks it leaves out.
- `property` is regenerated.

CDB → OneLibrary → CDB loses `track_count` and `disc_count`, which OneLibrary has no column for: export leaves them out, and an import leaves them null. `TestTotals` checks that they change nothing else.

`TestWired` imports `testdata/wired` (one track, two playlists and 28 My Tags, with artwork and ANLZ files) and checks:

- the import against `testdata/wired.golden.json`;
- the export against the original, table by table, except the columns and tables listed above;
- the artwork and ANLZ bytes;
- that re-importing the export gives the same CDB.

`TestSources` in `importer` imports one library from iTunes, Traktor, OneLibrary and `export.pdb`, and expects the same tracks and playlists from each.

`TestNative` exports a library made in CDB, with cues, loops and a playlist folder, and imports it again.
