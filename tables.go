package cdb

import (
	"encoding/json"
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

type Beat [3]int64

func NewUUID() string {
	return uuid.NewV7().String()
}

func EncodeBeats(beats []Beat) (string, error) {
	if beats == nil {
		beats = []Beat{}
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
	}
	return beats, nil
}
