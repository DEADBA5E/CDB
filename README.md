# CDB

An open file format for DJ music libraries. One SQLite file holds your tracks, playlists, cues, beat grids, waveforms and artwork, so any tool can read and write them.

![Music folders, rekordbox USB drives and deadbea7 write to main.cdb, and sqlite3, l1nk and rexamp read it](doc/overview.svg)

## Motivation

DJ software keeps your playlists, cues and beat grids in its own private database. Every other tool has to reverse-engineer it, and audio file tags can't hold most of it. CDB puts that data in one documented file that you own, and that opens with `sqlite3`.

## How it works

Import a folder of music, then query it:

```sh
go install github.com/DEADBA5E/CDB/cmd/cdb@latest
cdb import ~/Music
cdb import -analyze -o ~/Music/iTunes/main.cdb ~/Music/iTunes/"iTunes Library.xml"
cdb import -o ~/Music/traktor.cdb -map /Users/old/Music=$HOME/Music collection.nml
cdb import -o /Volumes/USB/main.cdb /Volumes/USB

sqlite3 -header -column ~/Music/main.cdb "
  SELECT t.title, a.name AS artist, coalesce(n.bpm_100, t.bpm_100) / 100.0 AS bpm, coalesce(n.key, t.key) AS key
  FROM tracks t LEFT JOIN artists a ON a.uuid = t.artist_uuid
  LEFT JOIN analyses n ON n.track_uuid = t.uuid AND n.selected = 1
  LIMIT 10"
```

1. **Import.** `cdb` reads the tags and cover of every audio file and turns each `.m3u` file into a playlist. The audio itself stays where it is. Import again after adding, changing or moving files; your edits and playlists stay, and a playlist you reordered keeps its order until its `.m3u` file is edited.
2. **Tracks and catalogs.** A *track* is one recording. A *catalog* is a place it came from, such as a music folder, an iTunes library, a Traktor collection or a rekordbox USB drive. Two catalogs can hold the same track, each with its own playlists.
3. **Analyses.** An *analysis* is what one tool worked out about a track: its tempo, key, beats, cues, phrases and waveforms. A track can have several, and one of them is the current one. `cdb` doesn't analyze audio; [deadbea7](https://github.com/DEADBA5E/BEA7) does, and `cdb import -analyze` runs it after the import to add only what the library lacks.
4. **Files.** A library such as `main.cdb` describes a whole collection. A sidecar such as `track.mp3.cdb` describes the one audio file next to it. Both have the same tables.

[doc/spec.md](doc/spec.md) describes every table and column, and so does `.schema` in `sqlite3`.

Files made by an older version of CDB need an upgrade before they can be changed. Reading them needs none.

```sh
cdb version main.cdb           # main.cdb: 2.0
cdb migrate main.cdb           # version 2, upgraded in place
cdb migrate -o new.cdb old.cdb # version 1, from DEADCA7 or deadcatalog, copied to a new file
```

To read and write `.cdb` files from your own code in any language, start with [doc/versions.md](doc/versions.md).

### Use it from Go

`go get github.com/DEADBA5E/CDB`, import `cdb "github.com/DEADBA5E/CDB/v2"`, then move a playlist's 12th track to 3rd:

```go
db, err := cdb.Open(ctx, "main.cdb") // creates or validates, never migrates
if err != nil {
	return err
}
defer db.Close()
return cdb.MovePlaylistTrack(ctx, db, playlistUUID, 12, 3)
```

Every library of other software is a `Source`, so they all import the same way:

```go
var src importer.Source = onelib.Source{Root: "/Volumes/USB"} // or itunes.Source, traktor.Source, pdb.Source
catalog, report, err := importer.Import(ctx, db, src)         // report lists what CDB has no place for
```

| Package | Use |
| --- | --- |
| `v2` | Open, check, query, save and migrate version 2 libraries |
| `v1` | Read version 1 libraries, with their own schema and queries |
| `migrate` | Convert a version 1 library to version 2 |
| `cdb` | Tell which version a file has |
| `folder` | Sync a library with a music folder, and write playlists back to `.m3u` |
| `importer` | Import the library of other DJ software: a `Source` from `itunes`, `traktor`, `onelib` or `pdb`, or your own |
| `itunes` | Read the XML export of iTunes or Music.app |
| `traktor` | Read a Traktor collection |
| `traktor/trmd` | Read the tempo, key, cues and loudness Traktor keeps inside MP3 files |
| `onelib` | Import and export rekordbox [OneLibrary](doc/onelib.md) USB drives |
| `pdb` | Import, read and write `export.pdb`, the database older players read, from the same tables as `onelib` |
| `anlz` | Read cues from rekordbox analysis files, and make those files player-ready |
| `cdbtest` | A small library, and what players should show of it, to test programs that serve or export one |
| `source` | Find the library a folder, audio file or `.cdb` belongs to |
| `cli` | Build commands with the same flags, help and exit codes as `cdb` |

`onelib` keeps beat grids, phrases and waveforms as the original rekordbox files, and doesn't parse them into tables yet.

## Development

```sh
go install tool     # god: checks, tests and reviews
god hooks install
god fix             # regenerate the query code after changing v2/migrations/ or a queries.sql
god vet
god test
```

## License

[MIT](LICENSE)
