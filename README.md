# CDB

Universal DJ library format based on SQLite, compatible with AlphaTheta OneLibrary.

A CDB file holds tracks, playlists, cues, output from any number of analysis engines, and track assets such as artwork, beat grids, shaders and visualizer data. A whole library and a single-track sidecar next to an audio file (`track.mp3.cdb`) use the same schema. It translates row for row to and from rekordbox's OneLibrary (`exportLibrary.db`) device export.

See [doc/schema.md](doc/schema.md) for the schema and the OneLibrary mapping.

## Use

```sh
go install github.com/DEADBA5E/CDB/cmd/cdb@latest
cdb import /Volumes/USB library.cdb   # read PIONEER/rekordbox/exportLibrary.db, artwork and ANLZ files
cdb export library.cdb /Volumes/USB   # write them back
cdb sidecar write library.cdb <track uuid> track.mp3.cdb
cdb sidecar read library.cdb track.mp3.cdb
cdb schema
```

From Go (pure Go, no cgo):

```go
db, err := cdb.Open(ctx, "library.cdb")
lib, err := onelib.Import(ctx, db, "/Volumes/USB")
lib, err = cdb.Load(ctx, db)  // cdb.Library: Tracks, Analyses, Cues, Assets, Playlists, ...
err = cdb.Save(ctx, other, lib.Track(uuid))
```

## Development

Checks, hooks and reviews come from [C0DE](https://github.com/DEADBA5E/C0DE)'s `god`:

```sh
go install tool
god hooks install
god fix && god vet && god test
```

The schema is `migrations/`, queries are `queries.sql` (sqlc), and the reference fixture is `testdata/wired`, a rekordbox USB export.
