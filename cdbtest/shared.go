package cdbtest

import (
	"cmp"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"

	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"

	"github.com/DEADBA5E/CDB/anlz"
	"github.com/DEADBA5E/CDB/onelib"
)

// ! A Track is what a player should show of one, wherever it reads it from.
type Track struct {
	Album, Artist, Color, Comment, File, Genre, Key, Label, Remixer, Title string
	BPM100, Number, Rating, Year                                           int64
	Cues                                                                   []Cue
}

// ! A Cue is a memory cue when Slot is 0, and otherwise hot cue A (1) to H (8). Color is a hot cue's code or a memory
// ! cue's color, and LoopMs is 0 for a cue that isn't a loop.
type Cue struct {
	Color, LoopMs, Slot, TimeMs int64
	Comment                     string
}

// ! A Playlist is a folder when it has no tracks. Tracks are titles.
type Playlist struct {
	Name, Parent string
	Tracks       []string
}

const (
	analysisWins = "Analysis wins"
	noAnalysis   = "No analysis"
	tagsFill     = "Tags fill in"
)

// ! SharedTracks and SharedPlaylists are what players should show of the library that Shared makes, by title and name.
func SharedTracks() []Track {
	return []Track{
		{
			Album: "Homogenic", Artist: "Björk", BPM100: 12800, Color: "Red", Comment: "peak time", Cues: []Cue{
				{Color: 42, Slot: 1}, {Color: 21, Slot: 3, TimeMs: 100}, {Comment: "Drop é", LoopMs: 400, Slot: 4, TimeMs: 200}, {Color: 1, Slot: 8, TimeMs: 300},
				{Color: 3, Comment: "in", TimeMs: 50}, {LoopMs: 600, TimeMs: 500},
			}, File: "House/one.wav", Genre: "House", Key: "Em",
			Label: "One Little Indian", Number: 7, Rating: 4, Remixer: "Barker", Title: analysisWins,
			Year: 1997,
		},
		{Artist: "Barker", BPM100: 17400, File: "Techno/three.wav", Key: "F#", Title: noAnalysis},
		{Artist: "Barker", BPM100: 9050, Cues: []Cue{{Slot: 5, TimeMs: 250}}, File: "House/two.wav", Key: "Am", Title: tagsFill},
	}
}

func SharedPlaylists() []Playlist {
	return []Playlist{{Name: "Gigs"}, {Name: "NYE", Parent: "Gigs", Tracks: []string{noAnalysis, analysisWins, noAnalysis}}, {Name: "Set", Tracks: []string{tagsFill, analysisWins}}}
}

// ! Shared makes the library in a folder's main.cdb, with audio files of a second.
func Shared(ctx context.Context, dir string) (*sql.DB, error) {
	want := SharedTracks()
	files := make([]string, len(want))
	for i, t := range want {
		files[i] = t.File
	}
	if err := Tracks(dir, files...); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "Set.m3u8"), []byte("House/two.wav\nHouse/one.wav\n"), 0o644); err != nil {
		return nil, errors.Wrap(err, "cdbtest")
	}
	if err := os.WriteFile(filepath.Join(dir, "NYE.m3u8"), []byte("Techno/three.wav\nHouse/one.wav\nTechno/three.wav\n"), 0o644); err != nil {
		return nil, errors.Wrap(err, "cdbtest")
	}
	db, err := Library(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := share(ctx, db, want); err != nil {
		return nil, errors.CombineErrors(errors.Wrap(err, "cdbtest"), db.Close())
	}
	return db, nil
}

func share(ctx context.Context, db *sql.DB, want []Track) error {
	var failed error
	exec := func(query string, args ...any) {
		if failed == nil {
			_, failed = db.ExecContext(ctx, query, args...)
		}
	}
	artist, album := map[string]string{"": ""}, cdb.NewUUID()
	for _, t := range want {
		for _, name := range []string{t.Artist, t.Remixer} {
			if _, ok := artist[name]; !ok {
				artist[name] = cdb.NewUUID()
				exec(`INSERT INTO artists (name, uuid) VALUES (?, ?)`, name, artist[name])
			}
		}
	}
	exec(`INSERT INTO albums (name, uuid) VALUES (?, ?)`, want[0].Album, album)
	for _, t := range want {
		name := filepath.Base(t.File)
		exec(`UPDATE tracks SET artist_uuid = nullif(?, ''), color = nullif(?, ''), comment = ?, genre = nullif(?, ''), rating = ?, record_label = nullif(?, ''),
			remixer_uuid = nullif(?, ''), title = ?, track_number = ?, year = ? WHERE file_name = ?`,
			artist[t.Artist], t.Color, t.Comment, t.Genre, t.Rating*cdb.RatingPerStar, t.Label, artist[t.Remixer], t.Title, t.Number, t.Year, name)
		exec(`DELETE FROM cues WHERE analysis_uuid IN (SELECT a.uuid FROM analyses a JOIN tracks t ON t.uuid = a.track_uuid WHERE t.file_name = ?)`, name)
		for i, c := range t.Cues {
			kind, code, color := onelib.CueMemory, any(nil), any(c.Color)
			if c.Slot > 0 {
				kind, code, color = onelib.CueHot, c.Color, nil
			}
			exec(`INSERT INTO cues (analysis_uuid, color_code, color_id, comment, cue_index, hot_cue, kind, loop_time_ms, time_ms)
				SELECT a.uuid, nullif(?, 0), nullif(?, 0), nullif(?, ''), ?, nullif(?, 0), ?, nullif(?, 0), ? FROM analyses a JOIN tracks t ON t.uuid = a.track_uuid WHERE t.file_name = ?`,
				code, color, c.Comment, i, cdb.HotCueNumber(c.Slot), kind, c.LoopMs, c.TimeMs, name)
		}
	}
	exec(`UPDATE tracks SET album_uuid = ?, bpm_100 = 12000, "key" = '8A' WHERE title = ?`, album, analysisWins)
	exec(`UPDATE analyses SET bpm_100 = 12800, "key" = '9A' WHERE track_uuid = (SELECT uuid FROM tracks WHERE title = ?)`, analysisWins)
	exec(`UPDATE tracks SET bpm_100 = 9050, "key" = '8A' WHERE title = ?`, tagsFill)
	exec(`UPDATE tracks SET bpm_100 = 17400, "key" = '2B' WHERE title = ?`, noAnalysis)
	for _, table := range []string{"analysis_files", "analyses"} {
		column := map[string]string{"analyses": "uuid", "analysis_files": "analysis_uuid"}[table]
		exec(`DELETE FROM `+table+` WHERE `+column+` IN (SELECT a.uuid FROM analyses a JOIN tracks t ON t.uuid = a.track_uuid WHERE t.title = ?)`, noAnalysis)
	}
	folder := cdb.NewUUID()
	exec(`INSERT INTO catalog_playlists (catalog_uuid, kind, name, position, uuid) SELECT catalog_uuid, 'folder', 'Gigs', 0, ? FROM catalog_playlists LIMIT 1`, folder)
	exec(`UPDATE catalog_playlists SET parent_uuid = ? WHERE name = 'NYE'`, folder)
	return failed
}

// ! FromTables is what a player shows of a drive's database. Read returns a file on the drive.
func FromTables(t onelib.Tables, read func(path string) ([]byte, error)) ([]Track, []Playlist, error) {
	rows := func(name string) []onelib.Row {
		if t.Tables[name] == nil {
			return nil
		}
		return t.Tables[name].Rows
	}
	names := func(table, id string) map[int64]string {
		out := map[int64]string{}
		for _, r := range rows(table) {
			out[number(r[id])] = text(r["name"])
		}
		return out
	}
	albums, artists, colors := names("album", "album_id"), names("artist", "artist_id"), names("color", "color_id")
	genres, keys, labels := names("genre", "genre_id"), names("key", "key_id"), names("label", "label_id")
	var tracks []Track
	titles := map[int64]string{}
	for _, r := range rows("content") {
		out := Track{
			Album: albums[number(r["album_id"])], Artist: artists[number(r["artist_id_artist"])], BPM100: number(r["bpmx100"]), Color: colors[number(r["color_id"])],
			Comment: text(r["djComment"]), File: text(r["path"]), Genre: genres[number(r["genre_id"])], Key: keys[number(r["key_id"])], Label: labels[number(r["label_id"])],
			Number: number(r["trackNo"]), Rating: number(r["rating"]), Remixer: artists[number(r["artist_id_remixer"])], Title: text(r["title"]), Year: number(r["releaseYear"]),
		}
		titles[number(r["content_id"])] = out.Title
		if dat := text(r["analysisDataFilePath"]); dat != "" {
			var files []cdb.AnalysisFile
			for _, ext := range []string{"DAT", "EXT"} {
				b, err := read(dat[:len(dat)-len(ext)] + ext)
				if err != nil {
					return nil, nil, err
				}
				files = append(files, cdb.AnalysisFile{Data: b, Kind: ext})
			}
			out.Cues = Cues(anlz.Cues(files))
		}
		tracks = append(tracks, out)
	}
	slices.SortFunc(tracks, func(a, b Track) int { return cmp.Compare(a.Title, b.Title) })
	lists := map[int64]string{}
	for _, r := range rows("playlist") {
		lists[number(r["playlist_id"])] = text(r["name"])
	}
	entries := slices.Clone(rows("playlist_content"))
	slices.SortStableFunc(entries, func(a, b onelib.Row) int { return cmp.Compare(number(a["sequenceNo"]), number(b["sequenceNo"])) })
	var playlists []Playlist
	for _, r := range rows("playlist") {
		out := Playlist{Name: text(r["name"]), Parent: lists[number(r["playlist_id_parent"])]}
		for _, e := range entries {
			if number(e["playlist_id"]) == number(r["playlist_id"]) {
				out.Tracks = append(out.Tracks, titles[number(e["content_id"])])
			}
		}
		playlists = append(playlists, out)
	}
	slices.SortFunc(playlists, func(a, b Playlist) int { return cmp.Compare(a.Name, b.Name) })
	return tracks, playlists, nil
}

// ! Cues is what a player shows of a track's cues: the hot cues by slot, and then the memory cues by time.
func Cues(cues []cdb.Cue) []Cue {
	var out []Cue
	for _, c := range cues {
		cue := Cue{Color: number(c.ColorID), Comment: text(c.Comment), LoopMs: number(c.LoopTimeMs), Slot: cdb.HotCueSlot(number(c.HotCue)), TimeMs: number(c.TimeMs)}
		if cue.Slot > 0 {
			cue.Color = c.HotCueColor()
		}
		out = append(out, cue)
	}
	slices.SortStableFunc(out, func(a, b Cue) int {
		return cmp.Or(cmp.Compare(uint64(a.Slot-1), uint64(b.Slot-1)), cmp.Compare(a.TimeMs, b.TimeMs))
	})
	return out
}

func number(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case *int64:
		if n != nil {
			return *n
		}
	}
	return 0
}

func text(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case *string:
		if s != nil {
			return *s
		}
	}
	return ""
}
