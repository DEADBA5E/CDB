# CDB

Universal DJ library format based on SQLite, compatible with AlphaTheta OneLibrary.

A CDB file holds tracks, the sources (catalogs) they were seen in, playlists, cues, output from any number of analysis engines, and track assets such as artwork, beat grids, shaders and visualizer data. Duplicates across sources point at one track; near duplicates and replacements are links between tracks. A whole library and a single-track sidecar next to an audio file (`track.mp3.cdb`) use the same schema. It translates row for row to and from rekordbox's OneLibrary (`exportLibrary.db`) device export.

See [doc/schema.md](doc/schema.md) for the schema and the OneLibrary mapping.

## Use

```sh
go install github.com/DEADBA5E/CDB/cmd/cdb@latest
cdb import /Volumes/USB library.cdb              # read PIONEER/rekordbox/exportLibrary.db, artwork and ANLZ files as a catalog
cdb catalogs library.cdb
cdb export library.cdb /Volumes/USB <catalog>    # write a catalog back; omit the catalog for the whole library
cdb dupes library.cdb
cdb merge library.cdb <from track> <into track>
cdb link library.cdb replaces <new track> <old track>
cdb sidecar write library.cdb <track uuid> track.mp3.cdb
cdb sidecar read library.cdb track.mp3.cdb
cdb schema
```

From Go (pure Go, no cgo):

```go
db, err := cdb.Open(ctx, "library.cdb")
catalog, err := onelib.Import(ctx, db, "/Volumes/USB")
lib, err := cdb.Load(ctx, db)  // cdb.Library: Tracks, Analyses, Cues, Assets, Playlists, ...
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
