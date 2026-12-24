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
INSERT INTO tracks (added_at, album_uuid, artist_uuid, bitrate, bpm_100, color, comment, composer_uuid, disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name, original_artist_uuid, play_count, rating, record_label, released_at, remixer_uuid, sample_depth, sample_rate, title, track_number, uuid, year)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertTrack :exec
INSERT INTO tracks (added_at, album_uuid, artist_uuid, bitrate, bpm_100, color, comment, composer_uuid, disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name, original_artist_uuid, play_count, rating, record_label, released_at, remixer_uuid, sample_depth, sample_rate, title, track_number, uuid, year)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uuid) DO UPDATE SET added_at=excluded.added_at, album_uuid=excluded.album_uuid, artist_uuid=excluded.artist_uuid, bitrate=excluded.bitrate, bpm_100=excluded.bpm_100, color=excluded.color, comment=excluded.comment, composer_uuid=excluded.composer_uuid, disc_number=excluded.disc_number, duration=excluded.duration, file_name=excluded.file_name, file_path=excluded.file_path, file_size=excluded.file_size, genre=excluded.genre, isrc=excluded.isrc, "key"=excluded."key", mix_name=excluded.mix_name, original_artist_uuid=excluded.original_artist_uuid, play_count=excluded.play_count, rating=excluded.rating, record_label=excluded.record_label, released_at=excluded.released_at, remixer_uuid=excluded.remixer_uuid, sample_depth=excluded.sample_depth, sample_rate=excluded.sample_rate, title=excluded.title, track_number=excluded.track_number, year=excluded.year;

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY rowid;

-- name: InsertArtworkFile :exec
INSERT INTO artwork_files (data, file_index, kind, mime, path, provider, sha256, track_uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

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
INSERT INTO waveforms (analysis_uuid, data, entry_bytes, entry_count, kind, rate, source, waveform_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListWaveforms :many
SELECT * FROM waveforms ORDER BY rowid;

-- name: InsertCatalogTrack :exec
INSERT INTO catalog_tracks (added_at, album, album_artist, artist, audio_fingerprint, audio_sha256, bitrate, bpm_100, catalog_uuid, color, comment, composer, disc_number, duration, external_ids, file_name, file_path, file_sha256, file_size, file_uri, genre, isrc, "key", mix_name, observed_at, original_artist, play_count, provider, rating, record_label, released_at, remixer, sample_depth, sample_rate, title, track_number, track_uuid, uuid, year)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertCatalogTrack :exec
INSERT INTO catalog_tracks (added_at, album, album_artist, artist, audio_fingerprint, audio_sha256, bitrate, bpm_100, catalog_uuid, color, comment, composer, disc_number, duration, external_ids, file_name, file_path, file_sha256, file_size, file_uri, genre, isrc, "key", mix_name, observed_at, original_artist, play_count, provider, rating, record_label, released_at, remixer, sample_depth, sample_rate, title, track_number, track_uuid, uuid, year)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (uuid) DO UPDATE SET added_at=excluded.added_at, album=excluded.album, album_artist=excluded.album_artist, artist=excluded.artist, audio_fingerprint=excluded.audio_fingerprint, audio_sha256=excluded.audio_sha256, bitrate=excluded.bitrate, bpm_100=excluded.bpm_100, catalog_uuid=excluded.catalog_uuid, color=excluded.color, comment=excluded.comment, composer=excluded.composer, disc_number=excluded.disc_number, duration=excluded.duration, external_ids=excluded.external_ids, file_name=excluded.file_name, file_path=excluded.file_path, file_sha256=excluded.file_sha256, file_size=excluded.file_size, file_uri=excluded.file_uri, genre=excluded.genre, isrc=excluded.isrc, "key"=excluded."key", mix_name=excluded.mix_name, observed_at=excluded.observed_at, original_artist=excluded.original_artist, play_count=excluded.play_count, provider=excluded.provider, rating=excluded.rating, record_label=excluded.record_label, released_at=excluded.released_at, remixer=excluded.remixer, sample_depth=excluded.sample_depth, sample_rate=excluded.sample_rate, title=excluded.title, track_number=excluded.track_number, track_uuid=excluded.track_uuid, year=excluded.year;

-- name: ListCatalogTracks :many
SELECT * FROM catalog_tracks ORDER BY rowid;

-- name: InsertCatalogPlaylist :exec
INSERT INTO catalog_playlists (catalog_uuid, kind, name, parent_uuid, position, uuid)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListCatalogPlaylists :many
SELECT * FROM catalog_playlists ORDER BY rowid;

-- name: InsertCatalogPlaylistTrack :exec
INSERT INTO catalog_playlist_tracks (catalog_track_uuid, catalog_uuid, playlist_uuid, position)
VALUES (?, ?, ?, ?);

-- name: ListCatalogPlaylistTracks :many
SELECT * FROM catalog_playlist_tracks ORDER BY rowid;
