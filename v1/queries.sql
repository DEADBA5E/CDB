-- name: ListActivities :many
SELECT * FROM activities ORDER BY rowid;

-- name: ListActivityChanges :many
SELECT * FROM activity_changes WHERE activity_uuid = ? ORDER BY change_index;

-- name: ListAlbums :many
SELECT * FROM albums ORDER BY id;

-- name: ListAnalyses :many
SELECT * FROM analyses ORDER BY id;

-- name: ListAnalysisCues :many
SELECT * FROM cues WHERE analysis_id = ? ORDER BY cue_index;

-- name: ListAnalysisFiles :many
SELECT * FROM analysis_files WHERE analysis_id = ? ORDER BY kind;

-- name: ListAnalysisPhrases :many
SELECT * FROM phrases WHERE analysis_id = ? ORDER BY phrase_index;

-- name: ListAnalysisWaveforms :many
SELECT * FROM waveforms WHERE analysis_id = ? ORDER BY waveform_id;

-- name: ListArtists :many
SELECT * FROM artists ORDER BY id;

-- name: ListCatalogFiles :many
SELECT * FROM catalog_files WHERE catalog_uuid = ? ORDER BY id;

-- name: ListCatalogPlaylists :many
SELECT * FROM catalog_playlists ORDER BY rowid;

-- name: ListCatalogTracks :many
SELECT * FROM catalog_tracks ORDER BY rowid;

-- name: ListCatalogs :many
SELECT * FROM catalogs ORDER BY id;

-- name: ListPlaylistTracks :many
SELECT * FROM catalog_playlist_tracks WHERE playlist_uuid = ? ORDER BY position;

-- name: ListTrackArtwork :many
SELECT * FROM artwork_files WHERE track_uuid = ? ORDER BY file_index;

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY rowid;

-- name: GetBeatGrid :one
SELECT * FROM beats WHERE analysis_id = ?;

-- name: GetVBRInfo :one
SELECT * FROM vbr_info WHERE analysis_id = ?;
