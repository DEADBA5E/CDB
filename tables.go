package cdb

import (
	"encoding/json"
	"math"
	"uuid"

	"github.com/cockroachdb/errors"
)

const (
	TableActivities            = "activities"
	TableActivityChanges       = "activity_changes"
	TableAlbums                = "albums"
	TableAnalyses              = "analyses"
	TableAnalysisFiles         = "analysis_files"
	TableArtists               = "artists"
	TableArtworkFiles          = "artwork_files"
	TableBeats                 = "beats"
	TableCatalogFiles          = "catalog_files"
	TableCatalogPlaylistTracks = "catalog_playlist_tracks"
	TableCatalogPlaylists      = "catalog_playlists"
	TableCatalogTracks         = "catalog_tracks"
	TableCatalogs              = "catalogs"
	TableCues                  = "cues"
	TablePhrases               = "phrases"
	TableTracks                = "tracks"
	TableVBRInfo               = "vbr_info"
	TableWaveforms             = "waveforms"
)

type Beat [4]int64

func NewUUID() string {
	return uuid.NewV7().String()
}

func EncodeBeats(beats []Beat) (string, error) {
	if beats == nil {
		beats = []Beat{}
	}
	for i, b := range beats {
		if err := b.check(i); err != nil {
			return "", err
		}
	}
	data, err := json.Marshal(beats)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func DecodeBeats(value string) ([]Beat, error) {
	var entries [][]int64
	if err := json.Unmarshal([]byte(value), &entries); err != nil {
		return nil, errors.Wrap(err, "beats_json")
	}
	if entries == nil {
		return nil, errors.New("beats_json: not an array")
	}
	beats := make([]Beat, len(entries))
	for i, e := range entries {
		if len(e) != len(beats[i]) {
			return nil, errors.Errorf("beats_json: beat %d has %d values, want %d", i, len(e), len(beats[i]))
		}
		beats[i] = Beat(e)
		if err := beats[i].check(i); err != nil {
			return nil, err
		}
	}
	return beats, nil
}

func (b Beat) check(i int) error {
	number, bpm, ms, us := b[0], b[1], b[2], b[3]
	switch {
	case number < 1 || number > 4:
		return errors.Errorf("beats_json: beat %d beat_number %d is not 1 to 4", i, number)
	case bpm < 0 || bpm > math.MaxUint16:
		return errors.Errorf("beats_json: beat %d bpm_100 %d is not a 16-bit value", i, bpm)
	case ms < 0 || ms > math.MaxUint32:
		return errors.Errorf("beats_json: beat %d time_ms %d is not a 32-bit value", i, ms)
	case us-ms*1000 < 0 || us-ms*1000 > math.MaxUint16:
		return errors.Errorf("beats_json: beat %d time_us %d is not time_ms %d plus a 16-bit fraction", i, us, ms)
	}
	return nil
}
