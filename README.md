# CDB

An open DJ library format based on SQLite. A `.cdb` file holds a whole music library, or sits next to one audio file as its sidecar, with track metadata, beat grids, cues, phrases, waveforms, artwork, playlists and the source catalogs they came from.

See [doc/spec.md](doc/spec.md) for the format.

## Go

```go
import cdb "github.com/DEADBA5E/CDB"

db, err := cdb.Open(ctx, "main.cdb")         // creates or validates
db, err := cdb.OpenReadOnly(ctx, "main.cdb") // never writes
err = cdb.Validate(ctx, db)                  // version, shape, integrity, invariants
```

The module is pure Go (no cgo).
