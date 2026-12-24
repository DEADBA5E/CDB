# CDB

An open DJ library format based on SQLite. A `.cdb` file holds a whole music library, or sits next to one audio file as its sidecar, with track metadata, beat grids, cues, phrases, waveforms, artwork, playlists and the source catalogs they came from.

See [doc/spec.md](doc/spec.md) for the format.

## Import a folder

```sh
go install github.com/DEADBA5E/CDB/cmd/cdb@latest
cdb import ~/Music/Tidal                  # into the folder's library, or a new main.cdb in it
cdb import -o tidal.cdb ~/Music/Tidal     # into a library elsewhere
```

It reads the tags and artwork of every audio file, and turns each `.m3u` or `.m3u8` into a playlist. Files tagged with the same source URL share one track. Import the folder again to pick up new, changed and moved files and playlists. Analyses, edited metadata, reordered playlists and other playlists stay, and a track or playlist whose file is gone is kept. A playlist follows its file again once the file is edited. One audio file can be imported the same way, into its sidecar.

## Go

```go
import cdb "github.com/DEADBA5E/CDB"

db, err := cdb.Open(ctx, "main.cdb")         // creates or validates
db, err := cdb.OpenReadOnly(ctx, "main.cdb") // never writes
db, err := cdb.OpenQuick(ctx, "main.cdb")    // never writes, checks the schema but not the data
err = cdb.Validate(ctx, db)                  // version, shape, integrity, invariants

q := cdb.New(db)
tracks, err := q.ListTrackSummaries(ctx)             // every playlist entry and catalog track, without blobs
track, err := q.GetTrackSummaryByPath(ctx, cdb.GetTrackSummaryByPathParams{CatalogUuid: catalog, FilePath: &path})
wave, err := q.GetWaveform(ctx, cdb.GetWaveformParams{AnalysisUuid: *track.AnalysisUuid, Kind: &kind})
overviews, err := q.ListSelectedWaveforms(ctx, &kind) // one per track

err = cdb.MovePlaylistTrack(ctx, db, playlist, 12, 3)
err = folder.WritePlaylist(ctx, db, playlist)        // the library's order, back to the .m3u
```

`source.Resolve` finds the library that a folder, audio file or `.cdb` belongs to, and `cli` runs commands with the same flags, help and exit codes as `cdb`, for other tools to share.

The module is pure Go (no cgo).
