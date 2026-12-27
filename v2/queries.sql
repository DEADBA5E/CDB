-- name: InsertCatalog :exec
INSERT INTO catalogs (created_at, kind, name, source_audio_path, source_audio_sha256, source_uri, updated_at, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListCatalogs :many
SELECT * FROM catalogs ORDER BY rowid;

-- name: InsertCatalogFile :exec
INSERT INTO catalog_files (catalog_uuid, data, imported_at, kind, path, sha256, size_bytes, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListCatalogFiles :many
SELECT * FROM catalog_files ORDER BY rowid;

-- name: InsertArtist :exec
INSERT INTO artists (name, uuid)
VALUES (?, ?);

-- name: ListArtists :many
SELECT * FROM artists ORDER BY rowid;

-- name: InsertAlbum :exec
INSERT INTO albums (artist_uuid, name, uuid)
VALUES (?, ?, ?);

-- name: ListAlbums :many
SELECT * FROM albums ORDER BY rowid;

-- name: InsertTrack :exec
INSERT INTO tracks (added_at, album_uuid, artist_uuid, bitrate, bpm_100, color, comment, composer_uuid, disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name, original_artist_uuid, play_count, rating, record_label, released_at, remixer_uuid, sample_depth, sample_rate, title, track_number, uuid, year, track_count, disc_count)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertTrack :exec
INSERT INTO tracks (added_at, album_uuid, artist_uuid, bitrate, bpm_100, color, comment, composer_uuid, disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name, original_artist_uuid, play_count, rating, record_label, released_at, remixer_uuid, sample_depth, sample_rate, title, track_number, uuid, year, track_count, disc_count)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uuid) DO UPDATE SET added_at=excluded.added_at, album_uuid=excluded.album_uuid, artist_uuid=excluded.artist_uuid, bitrate=excluded.bitrate, bpm_100=excluded.bpm_100, color=excluded.color, comment=excluded.comment, composer_uuid=excluded.composer_uuid, disc_number=excluded.disc_number, duration=excluded.duration, file_name=excluded.file_name, file_path=excluded.file_path, file_size=excluded.file_size, genre=excluded.genre, isrc=excluded.isrc, "key"=excluded."key", mix_name=excluded.mix_name, original_artist_uuid=excluded.original_artist_uuid, play_count=excluded.play_count, rating=excluded.rating, record_label=excluded.record_label, released_at=excluded.released_at, remixer_uuid=excluded.remixer_uuid, sample_depth=excluded.sample_depth, sample_rate=excluded.sample_rate, title=excluded.title, track_number=excluded.track_number, year=excluded.year, track_count=excluded.track_count, disc_count=excluded.disc_count;

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY rowid;

-- name: InsertArtworkFile :exec
INSERT INTO artwork_files (data, file_index, kind, mime, path, provider, sha256, track_uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertArtworkFile :exec
INSERT INTO artwork_files (data, file_index, kind, mime, path, provider, sha256, track_uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (track_uuid, file_index) DO UPDATE SET data=excluded.data, kind=excluded.kind, mime=excluded.mime, path=excluded.path, provider=excluded.provider, sha256=excluded.sha256;

-- name: ListArtworkFiles :many
SELECT * FROM artwork_files ORDER BY rowid;

-- name: InsertAnalysis :exec
INSERT INTO analyses (analyzed_at, audio_path, bpm_100, gain, "key", lufs, peak, phrase_end_beat, provider, selected, track_uuid, uuid, version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAnalyses :many
SELECT * FROM analyses ORDER BY rowid;

-- name: InsertAnalysisFile :exec
INSERT INTO analysis_files (analysis_uuid, data, kind, path, sha256)
VALUES (?, ?, ?, ?, ?);

-- name: ListAnalysisFiles :many
SELECT * FROM analysis_files ORDER BY rowid;

-- name: InsertBeatGrid :exec
INSERT INTO beats (analysis_uuid, beats_json)
VALUES (?, ?);

-- name: ListBeatGrids :many
SELECT * FROM beats ORDER BY rowid;

-- name: InsertCue :exec
INSERT INTO cues (analysis_uuid, color_blue, color_code, color_green, color_id, color_red, comment, cue_index, hot_cue, kind, list_type, loop_denominator, loop_numerator, loop_time_ms, source, time_ms)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListCues :many
SELECT * FROM cues ORDER BY rowid;

-- name: InsertPhrase :exec
INSERT INTO phrases (analysis_uuid, beat, "index", kind, kind_code, mood, mood_code, phrase_index, variant_1, variant_2, variant_3)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListPhrases :many
SELECT * FROM phrases ORDER BY rowid;

-- name: InsertVBRInfo :exec
INSERT INTO vbr_info (analysis_uuid, entries, entry_count)
VALUES (?, ?, ?);

-- name: ListVBRInfos :many
SELECT * FROM vbr_info ORDER BY rowid;

-- name: InsertWaveform :exec
INSERT INTO waveforms (analysis_uuid, data, entry_bytes, entry_count, kind, rate, source, waveform_id, data_packed)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListWaveforms :many
SELECT * FROM waveforms ORDER BY rowid;

-- name: InsertCatalogTrack :exec
INSERT INTO catalog_tracks (added_at, album, album_artist, artist, audio_fingerprint, audio_sha256, bitrate, bpm_100, catalog_uuid, color, comment, composer, disc_number, duration, external_ids, file_name, file_path, file_sha256, file_size, file_uri, genre, isrc, "key", mix_name, observed_at, original_artist, play_count, provider, rating, record_label, released_at, remixer, sample_depth, sample_rate, title, track_number, track_uuid, uuid, year, track_count, disc_count)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertCatalogTrack :exec
INSERT INTO catalog_tracks (added_at, album, album_artist, artist, audio_fingerprint, audio_sha256, bitrate, bpm_100, catalog_uuid, color, comment, composer, disc_number, duration, external_ids, file_name, file_path, file_sha256, file_size, file_uri, genre, isrc, "key", mix_name, observed_at, original_artist, play_count, provider, rating, record_label, released_at, remixer, sample_depth, sample_rate, title, track_number, track_uuid, uuid, year, track_count, disc_count)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uuid) DO UPDATE SET added_at=excluded.added_at, album=excluded.album, album_artist=excluded.album_artist, artist=excluded.artist, audio_fingerprint=excluded.audio_fingerprint, audio_sha256=excluded.audio_sha256, bitrate=excluded.bitrate, bpm_100=excluded.bpm_100, catalog_uuid=excluded.catalog_uuid, color=excluded.color, comment=excluded.comment, composer=excluded.composer, disc_number=excluded.disc_number, duration=excluded.duration, external_ids=excluded.external_ids, file_name=excluded.file_name, file_path=excluded.file_path, file_sha256=excluded.file_sha256, file_size=excluded.file_size, file_uri=excluded.file_uri, genre=excluded.genre, isrc=excluded.isrc, "key"=excluded."key", mix_name=excluded.mix_name, observed_at=excluded.observed_at, original_artist=excluded.original_artist, play_count=excluded.play_count, provider=excluded.provider, rating=excluded.rating, record_label=excluded.record_label, released_at=excluded.released_at, remixer=excluded.remixer, sample_depth=excluded.sample_depth, sample_rate=excluded.sample_rate, title=excluded.title, track_number=excluded.track_number, track_uuid=excluded.track_uuid, year=excluded.year, track_count=excluded.track_count, disc_count=excluded.disc_count;

-- name: ListCatalogTracks :many
SELECT * FROM catalog_tracks ORDER BY rowid;

-- name: InsertCatalogPlaylist :exec
INSERT INTO catalog_playlists (catalog_uuid, file_modified_at, file_path, kind, name, parent_uuid, position, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertCatalogPlaylist :exec
INSERT INTO catalog_playlists (catalog_uuid, file_modified_at, file_path, kind, name, parent_uuid, position, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uuid) DO UPDATE SET catalog_uuid=excluded.catalog_uuid, file_modified_at=excluded.file_modified_at, file_path=excluded.file_path, kind=excluded.kind, name=excluded.name, parent_uuid=excluded.parent_uuid, position=excluded.position;

-- name: GetCatalogPlaylist :one
SELECT * FROM catalog_playlists WHERE uuid = ?;

-- name: ListCatalogPlaylists :many
SELECT * FROM catalog_playlists ORDER BY rowid;

-- name: InsertCatalogPlaylistTrack :exec
INSERT INTO catalog_playlist_tracks (catalog_track_uuid, catalog_uuid, playlist_uuid, position)
VALUES (?, ?, ?, ?);

-- name: ListCatalogPlaylistTracks :many
SELECT * FROM catalog_playlist_tracks ORDER BY playlist_uuid, position;

-- name: ListPlaylistTracks :many
SELECT * FROM catalog_playlist_tracks WHERE playlist_uuid = ? ORDER BY position;

-- name: DeletePlaylistTrack :exec
DELETE FROM catalog_playlist_tracks WHERE playlist_uuid = ? AND position = ?;

-- name: SetPlaylistTrackPosition :exec
UPDATE catalog_playlist_tracks SET position = sqlc.arg(to_position) WHERE playlist_uuid = sqlc.arg(playlist_uuid) AND position = sqlc.arg(from_position);

-- name: ListTrackSummaries :many
SELECT p.uuid AS playlist_uuid, p.name AS playlist, pt.position, ct.uuid AS catalog_track_uuid, ct.catalog_uuid, ct.track_uuid, ct.file_path, t.title, ar.name AS artist, t.bpm_100, t."key", t.duration,
  a.uuid AS analysis_uuid, a.bpm_100 AS analysis_bpm_100, a."key" AS analysis_key
FROM catalog_tracks ct
JOIN tracks t ON t.uuid = ct.track_uuid
LEFT JOIN artists ar ON ar.uuid = t.artist_uuid
LEFT JOIN analyses a ON a.track_uuid = t.uuid AND a.selected = 1
LEFT JOIN catalog_playlist_tracks pt ON pt.catalog_track_uuid = ct.uuid
LEFT JOIN catalog_playlists p ON p.uuid = pt.playlist_uuid
ORDER BY p.position, p.name, p.uuid, pt.position, ct.file_path;

-- name: ListPlaylistTrackSummaries :many
SELECT pt.position, ct.uuid AS catalog_track_uuid, ct.track_uuid, ct.file_path, t.title, ar.name AS artist, t.bpm_100, t."key", t.duration,
  a.uuid AS analysis_uuid, a.bpm_100 AS analysis_bpm_100, a."key" AS analysis_key
FROM catalog_playlist_tracks pt
JOIN catalog_tracks ct ON ct.uuid = pt.catalog_track_uuid
JOIN tracks t ON t.uuid = ct.track_uuid
LEFT JOIN artists ar ON ar.uuid = t.artist_uuid
LEFT JOIN analyses a ON a.track_uuid = t.uuid AND a.selected = 1
WHERE pt.playlist_uuid = ?
ORDER BY pt.position;

-- name: GetTrackSummaryByPath :one
SELECT ct.uuid AS catalog_track_uuid, ct.track_uuid, ct.file_path, t.title, ar.name AS artist, t.bpm_100, t."key", t.duration,
  a.uuid AS analysis_uuid, a.bpm_100 AS analysis_bpm_100, a."key" AS analysis_key, a.phrase_end_beat
FROM catalog_tracks ct
JOIN tracks t ON t.uuid = ct.track_uuid
LEFT JOIN artists ar ON ar.uuid = t.artist_uuid
LEFT JOIN analyses a ON a.track_uuid = t.uuid AND a.selected = 1
WHERE ct.catalog_uuid = ? AND ct.file_path = ?
ORDER BY ct.file_uri IS NULL, ct.rowid
LIMIT 1;

-- name: GetWaveform :one
SELECT * FROM waveforms WHERE analysis_uuid = ? AND kind = ? ORDER BY waveform_id LIMIT 1;

-- name: ListSelectedWaveforms :many
SELECT a.track_uuid, w.* FROM analyses a
JOIN waveforms w ON w.analysis_uuid = a.uuid
WHERE a.selected = 1 AND w.kind = ?
  AND w.waveform_id = (SELECT min(o.waveform_id) FROM waveforms o WHERE o.analysis_uuid = w.analysis_uuid AND o.kind = w.kind)
ORDER BY a.rowid;

-- name: GetBeatGrid :one
SELECT * FROM beats WHERE analysis_uuid = ?;

-- name: ListAnalysisCues :many
SELECT * FROM cues WHERE analysis_uuid = ? ORDER BY cue_index;

-- name: ListAnalysisPhrases :many
SELECT * FROM phrases WHERE analysis_uuid = ? ORDER BY phrase_index;

-- name: InsertActivity :exec
INSERT INTO activities (applied_at, artifact_uri, created_at, dest_json, error, operation, options_json, src_json, status, summary_json, undone_at, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListActivities :many
SELECT * FROM activities ORDER BY rowid;

-- name: SetActivityStatus :exec
UPDATE activities SET status = ?, undone_at = ? WHERE uuid = ?;

-- name: InsertActivityChange :exec
INSERT INTO activity_changes (action, activity_uuid, after_json, before_json, change_index, key_json, table_name)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListAllActivityChanges :many
SELECT * FROM activity_changes ORDER BY rowid;

-- name: ListActivityChanges :many
SELECT * FROM activity_changes WHERE activity_uuid = ? ORDER BY change_index;
