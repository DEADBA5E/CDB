# CDB

An open DJ library format based on SQLite. A `.cdb` file holds a whole music library, or sits next to one audio file as its sidecar, with track metadata, beat grids, cues, phrases, waveforms, artwork, playlists and the source catalogs they came from.

See [doc/spec.md](doc/spec.md) for the format.

## Import a folder

```sh
go run ./cmd/cdb import ~/Music/Tidal tidal.cdb
```

It reads the tags and artwork of every audio file, and turns each `.m3u` or `.m3u8` into a playlist. Files tagged with the same source URL share one track. Import the folder again to pick up new, changed and moved files and playlists. Analyses, edited metadata and other playlists stay, and a track or playlist whose file is gone is kept. One audio file can be imported the same way, into its sidecar.

## Go

```go
import cdb "github.com/DEADBA5E/CDB"

db, err := cdb.Open(ctx, "main.cdb")         // creates or validates
db, err := cdb.OpenReadOnly(ctx, "main.cdb") // never writes
err = cdb.Validate(ctx, db)                  // version, shape, integrity, invariants
```

The module is pure Go (no cgo).
