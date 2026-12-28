package v2

import (
	"context"
	"database/sql"

	"github.com/cockroachdb/errors"
)

type Library struct {
	Activities            []Activity
	ActivityChanges       []ActivityChange
	Albums                []Album
	Analyses              []Analysis
	AnalysisFiles         []AnalysisFile
	Artists               []Artist
	ArtworkFiles          []ArtworkFile
	BeatGrids             []BeatGrid
	CatalogFiles          []CatalogFile
	CatalogPlaylistTracks []CatalogPlaylistTrack
	CatalogPlaylists      []CatalogPlaylist
	CatalogTracks         []CatalogTrack
	Catalogs              []Catalog
	Cues                  []Cue
	Phrases               []Phrase
	Tracks                []Track
	VBRInfos              []VBRInfo
	Waveforms             []Waveform
}

// ! Load reads every table of db. A packed waveform row has a nil Data: read its entries with
// ! WaveformData or UnpackWaveform.
func Load(ctx context.Context, db DBTX) (Library, error) {
	q := New(db)
	var lib Library
	var err error
	load := func(what string, f func() error) {
		if err == nil {
			err = errors.Wrapf(f(), "cdb: load %s", what)
		}
	}
	load(TableActivities, func() (e error) { lib.Activities, e = q.ListActivities(ctx); return })
	load(TableActivityChanges, func() (e error) { lib.ActivityChanges, e = q.ListAllActivityChanges(ctx); return })
	load(TableAlbums, func() (e error) { lib.Albums, e = q.ListAlbums(ctx); return })
	load(TableAnalyses, func() (e error) { lib.Analyses, e = q.ListAnalyses(ctx); return })
	load(TableAnalysisFiles, func() (e error) { lib.AnalysisFiles, e = q.ListAnalysisFiles(ctx); return })
	load(TableArtists, func() (e error) { lib.Artists, e = q.ListArtists(ctx); return })
	load(TableArtworkFiles, func() (e error) { lib.ArtworkFiles, e = q.ListArtworkFiles(ctx); return })
	load(TableBeats, func() (e error) { lib.BeatGrids, e = q.ListBeatGrids(ctx); return })
	load(TableCatalogFiles, func() (e error) { lib.CatalogFiles, e = q.ListCatalogFiles(ctx); return })
	load(TableCatalogPlaylistTracks, func() (e error) { lib.CatalogPlaylistTracks, e = q.ListCatalogPlaylistTracks(ctx); return })
	load(TableCatalogPlaylists, func() (e error) { lib.CatalogPlaylists, e = q.ListCatalogPlaylists(ctx); return })
	load(TableCatalogTracks, func() (e error) { lib.CatalogTracks, e = q.ListCatalogTracks(ctx); return })
	load(TableCatalogs, func() (e error) { lib.Catalogs, e = q.ListCatalogs(ctx); return })
	load(TableCues, func() (e error) { lib.Cues, e = q.ListCues(ctx); return })
	load(TablePhrases, func() (e error) { lib.Phrases, e = q.ListPhrases(ctx); return })
	load(TableTracks, func() (e error) { lib.Tracks, e = q.ListTracks(ctx); return })
	load(TableVBRInfo, func() (e error) { lib.VBRInfos, e = q.ListVBRInfos(ctx); return })
	load(TableWaveforms, func() (e error) { lib.Waveforms, e = q.ListWaveforms(ctx); return })
	return lib, err
}

func Save(ctx context.Context, db *sql.DB, lib Library) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: save")
	}
	defer tx.Rollback()
	if err := SaveTx(ctx, tx, lib); err != nil {
		return err
	}
	if err := Validate(ctx, tx); err != nil {
		return errors.Wrap(err, "cdb: save")
	}
	return errors.Wrap(tx.Commit(), "cdb: save")
}

func SaveTx(ctx context.Context, tx *sql.Tx, lib Library) error {
	if err := CheckWritable(ctx, tx); err != nil {
		return errors.Wrap(err, "cdb: save")
	}
	q := New(tx)
	insert := func(table string, n int, f func(i int) error) func() error {
		return func() error {
			for i := range n {
				if err := f(i); err != nil {
					return errors.Wrapf(err, "cdb: save %s", table)
				}
			}
			return nil
		}
	}
	for _, step := range []func() error{
		insert(TableCatalogs, len(lib.Catalogs), func(i int) error { return q.InsertCatalog(ctx, InsertCatalogParams(lib.Catalogs[i])) }),
		insert(TableCatalogFiles, len(lib.CatalogFiles), func(i int) error { return q.InsertCatalogFile(ctx, InsertCatalogFileParams(lib.CatalogFiles[i])) }),
		insert(TableArtists, len(lib.Artists), func(i int) error { return q.InsertArtist(ctx, InsertArtistParams(lib.Artists[i])) }),
		insert(TableAlbums, len(lib.Albums), func(i int) error { return q.InsertAlbum(ctx, InsertAlbumParams(lib.Albums[i])) }),
		insert(TableTracks, len(lib.Tracks), func(i int) error { return q.InsertTrack(ctx, InsertTrackParams(lib.Tracks[i])) }),
		insert(TableArtworkFiles, len(lib.ArtworkFiles), func(i int) error { return q.InsertArtworkFile(ctx, InsertArtworkFileParams(lib.ArtworkFiles[i])) }),
		insert(TableAnalyses, len(lib.Analyses), func(i int) error { return q.InsertAnalysis(ctx, InsertAnalysisParams(lib.Analyses[i])) }),
		insert(TableAnalysisFiles, len(lib.AnalysisFiles), func(i int) error { return q.InsertAnalysisFile(ctx, InsertAnalysisFileParams(lib.AnalysisFiles[i])) }),
		insert(TableBeats, len(lib.BeatGrids), func(i int) error { return q.InsertBeatGrid(ctx, InsertBeatGridParams(lib.BeatGrids[i])) }),
		insert(TableCues, len(lib.Cues), func(i int) error { return q.InsertCue(ctx, InsertCueParams(lib.Cues[i])) }),
		insert(TablePhrases, len(lib.Phrases), func(i int) error { return q.InsertPhrase(ctx, InsertPhraseParams(lib.Phrases[i])) }),
		insert(TableVBRInfo, len(lib.VBRInfos), func(i int) error { return q.InsertVBRInfo(ctx, InsertVBRInfoParams(lib.VBRInfos[i])) }),
		insert(TableWaveforms, len(lib.Waveforms), func(i int) error { return q.InsertWaveform(ctx, InsertWaveformParams(PackWaveform(lib.Waveforms[i]))) }),
		insert(TableCatalogTracks, len(lib.CatalogTracks), func(i int) error { return q.InsertCatalogTrack(ctx, InsertCatalogTrackParams(lib.CatalogTracks[i])) }),
		insert(TableCatalogPlaylists, len(lib.CatalogPlaylists), func(i int) error {
			return q.InsertCatalogPlaylist(ctx, InsertCatalogPlaylistParams(lib.CatalogPlaylists[i]))
		}),
		insert(TableCatalogPlaylistTracks, len(lib.CatalogPlaylistTracks), func(i int) error {
			return q.InsertCatalogPlaylistTrack(ctx, InsertCatalogPlaylistTrackParams(lib.CatalogPlaylistTracks[i]))
		}),
		insert(TableActivities, len(lib.Activities), func(i int) error { return q.InsertActivity(ctx, InsertActivityParams(lib.Activities[i])) }),
		insert(TableActivityChanges, len(lib.ActivityChanges), func(i int) error {
			return q.InsertActivityChange(ctx, InsertActivityChangeParams(lib.ActivityChanges[i]))
		}),
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}
