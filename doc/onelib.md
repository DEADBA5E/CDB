# OneLibrary

Package `onelib` imports and exports rekordbox's device database, OneLibrary (`PIONEER/rekordbox/exportLibrary.db`), in pure Go. The file is SQLCipher 4 with 4096-byte pages and the key every rekordbox install shares; `onelib.Decrypt` and `onelib.Encrypt` handle it without cgo.

`onelib.Import(ctx, db, root)` reads a device into a new catalog with kind `onelibrary`. It always creates new tracks, artists and albums; it doesn't match them against ones already in the library, so importing the same device twice duplicates it. `onelib.Export(ctx, db, catalog, root)` writes that catalog back as a device, with its artwork and ANLZ files; an empty catalog exports every track with no playlists.

| OneLibrary | CDB |
| --- | --- |
| `content` | A `tracks` row and a `catalog_tracks` row. `content_id` and `masterContentId` go in `external_ids`. Key names become Camelot. |
| `artist`, `album` | `artists`, `albums` |
| `genre`, `label`, `color`, `key` | Names on the track |
| `image` and the artwork files | `artwork_files`: the image at index 0 and its `_m` thumbnail at index 1. A cover from an audio file is exported in both sizes, 80 and 240 pixels. |
| `analysisDataFilePath` and the ANLZ files | A selected `rekordbox` analysis with the track's tempo and key, and its `.DAT`, `.EXT` and `.2EX` files in `analysis_files` |
| `cue` | `cues` on that analysis: kind 0 is a `memory_cue`, any other kind a `hot_cue` with that kind in `hot_cue`. Times are stored in milliseconds. |
| `playlist`, `playlist_content` | `catalog_playlists`, `catalog_playlist_tracks` |

## What doesn't round-trip

OneLibrary → CDB → OneLibrary keeps every value CDB has a column for, and a second import of an export matches the first. Export drops the rest:

- `content`: `masterDbId`, `analysedBits`, `contentLink`, the update counters and `artist_id_lyricist`. `dateCreated` is written as `dateAdded`.
- `cue`: sub-millisecond times, frame and MPEG offsets, and `isActiveLoop`.
- `history`, `myTag`, `hotCueBankList` and their items, and `recommendedLike`.
- `property` is regenerated.

`TestWired` imports `testdata/wired` (one track, two playlists and 28 My Tags, with artwork and ANLZ files) and checks:

- the import against `testdata/wired.golden.json`;
- the export against the original, table by table, except the columns and tables listed above;
- the artwork and ANLZ bytes;
- that re-importing the export gives the same CDB.

`TestNative` exports a library made in CDB, with cues, loops and a playlist folder, and imports it again.
