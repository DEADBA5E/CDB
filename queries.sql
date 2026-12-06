-- name: PutMeta :exec
INSERT INTO meta ("key", value) VALUES (?, ?)
ON CONFLICT ("key") DO UPDATE SET value = excluded.value;

-- name: ListMeta :many
SELECT * FROM meta ORDER BY "key";

-- name: InsertTrack :exec
INSERT INTO tracks (
  added_at, album, album_artist, artist, bitrate, color, comment, composer, created_at, disc_number, duration, ext,
  file_path, file_size, genre, isrc, "key", label, lyricist, mix_name, original_artist, play_count, rating,
  release_date, remixer, sample_depth, sample_rate, tempo, title, track_number, uuid, year
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY rowid;

-- name: GetTrack :one
SELECT * FROM tracks WHERE uuid = ?;

-- name: SetTrackExt :exec
UPDATE tracks SET ext = ? WHERE uuid = ?;

-- name: InsertAnalysis :exec
INSERT INTO analyses (created_at, engine, ext, "key", lufs, peak, selected, tempo, track_uuid, uuid, version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAnalyses :many
SELECT * FROM analyses ORDER BY rowid;

-- name: ListTrackAnalyses :many
SELECT * FROM analyses WHERE track_uuid = ? ORDER BY rowid;

-- name: SelectAnalysis :exec
UPDATE analyses SET selected = (uuid = sqlc.arg('uuid')) WHERE track_uuid = sqlc.arg('track_uuid');

-- name: InsertCue :exec
INSERT INTO cues (
  active_loop, analysis_uuid, color, comment, end_us, ext, kind, loop_denominator, loop_numerator, start_us,
  track_uuid, uuid
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListCues :many
SELECT * FROM cues ORDER BY rowid;

-- name: SetCueExt :exec
UPDATE cues SET ext = ? WHERE uuid = ?;

-- name: InsertAsset :exec
INSERT INTO assets (analysis_uuid, data, ext, kind, mime, path, sha256, size, track_uuid, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAssets :many
SELECT * FROM assets ORDER BY rowid;

-- name: ListTrackAssets :many
SELECT * FROM assets WHERE track_uuid = ? ORDER BY rowid;

-- name: InsertPlaylist :exec
INSERT INTO playlists (ext, folder, kind, name, parent_uuid, position, uuid) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListPlaylists :many
SELECT * FROM playlists ORDER BY rowid;

-- name: SetPlaylistExt :exec
UPDATE playlists SET ext = ? WHERE uuid = ?;

-- name: InsertPlaylistItem :exec
INSERT INTO playlist_items (cue_uuid, playlist_uuid, position, track_uuid) VALUES (?, ?, ?, ?);

-- name: ListPlaylistItems :many
SELECT * FROM playlist_items ORDER BY rowid;
