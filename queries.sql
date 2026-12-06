-- name: PutMeta :exec
INSERT INTO meta ("key", value) VALUES (?, ?)
ON CONFLICT ("key") DO UPDATE SET value = excluded.value;

-- name: ListMeta :many
SELECT * FROM meta ORDER BY "key";

-- name: InsertArtist :exec
INSERT INTO artists (ext, name, uuid) VALUES (?, ?, ?);

-- name: ListArtists :many
SELECT * FROM artists ORDER BY rowid;

-- name: InsertAlbum :exec
INSERT INTO albums (artist_uuid, ext, name, uuid) VALUES (?, ?, ?, ?);

-- name: ListAlbums :many
SELECT * FROM albums ORDER BY rowid;

-- name: InsertTrack :exec
INSERT INTO tracks (
  added_at, album, album_artist, album_uuid, artist, bitrate, color, comment, composer, created_at, disc_number, duration, ext,
  file_path, file_size, genre, isrc, "key", label, lyricist, mix_name, original_artist, play_count, rating,
  release_date, remixer, sample_depth, sample_rate, tempo, title, track_number, uuid, year
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY rowid;

-- name: GetTrack :one
SELECT * FROM tracks WHERE uuid = ?;

-- name: DeleteTrack :execrows
DELETE FROM tracks WHERE uuid = ?;

-- name: InsertTrackArtist :exec
INSERT INTO track_artists (artist_uuid, position, role, track_uuid) VALUES (?, ?, ?, ?);

-- name: ListTrackArtists :many
SELECT * FROM track_artists ORDER BY rowid;

-- name: InsertTrackLink :exec
INSERT INTO track_links (ext, kind, other_uuid, track_uuid) VALUES (?, ?, ?, ?);

-- name: ListTrackLinks :many
SELECT * FROM track_links ORDER BY rowid;

-- name: DeleteTrackLink :exec
DELETE FROM track_links WHERE track_uuid = ? AND other_uuid = ? AND kind = ?;

-- name: InsertCatalog :exec
INSERT INTO catalogs (created_at, ext, kind, name, uri, uuid) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListCatalogs :many
SELECT * FROM catalogs ORDER BY rowid;

-- name: InsertCatalogTrack :exec
INSERT INTO catalog_tracks (catalog_uuid, ext, file_sha256, file_size, path, seen_at, source_id, track_uuid, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListCatalogTracks :many
SELECT * FROM catalog_tracks ORDER BY rowid;

-- name: SetCatalogTrackTrack :exec
UPDATE catalog_tracks SET track_uuid = ? WHERE uuid = ?;

-- name: ListDuplicateFiles :many
SELECT file_sha256, group_concat(DISTINCT track_uuid) AS track_uuids FROM catalog_tracks
WHERE file_sha256 IS NOT NULL
GROUP BY file_sha256 HAVING count(DISTINCT track_uuid) > 1
ORDER BY file_sha256;

-- name: MergeCatalogTracks :exec
UPDATE catalog_tracks SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from');

-- name: MergePlaylistItems :exec
UPDATE playlist_items SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from');

-- name: MergeAnalyses :exec
UPDATE analyses SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from');

-- name: DeleteAnalysis :exec
DELETE FROM analyses WHERE uuid = ?;

-- name: MergeCueAnalysis :exec
UPDATE cues SET analysis_uuid = sqlc.arg('into') WHERE analysis_uuid = sqlc.arg('from');

-- name: UnselectAnalyses :exec
UPDATE analyses SET selected = 0 WHERE track_uuid = ?;

-- name: ListTrackCues :many
SELECT * FROM cues WHERE track_uuid = ? ORDER BY rowid;

-- name: MergeCueItems :exec
UPDATE playlist_items SET cue_uuid = sqlc.arg('into') WHERE cue_uuid = sqlc.arg('from');

-- name: DeleteCue :exec
DELETE FROM cues WHERE uuid = ?;

-- name: MergeCues :exec
UPDATE cues SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from');

-- name: MergeAssets :exec
UPDATE OR IGNORE assets SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from');

-- name: MergeTrackLinks :exec
UPDATE OR IGNORE track_links SET track_uuid = sqlc.arg('into') WHERE track_uuid = sqlc.arg('from') AND other_uuid <> sqlc.arg('into');

-- name: MergeTrackLinksOther :exec
UPDATE OR IGNORE track_links SET other_uuid = sqlc.arg('into') WHERE other_uuid = sqlc.arg('from') AND track_uuid <> sqlc.arg('into');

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

-- name: InsertAsset :exec
INSERT INTO assets (analysis_uuid, data, ext, kind, mime, path, sha256, size, track_uuid, uuid)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAssets :many
SELECT * FROM assets ORDER BY rowid;

-- name: ListTrackAssets :many
SELECT * FROM assets WHERE track_uuid = ? ORDER BY rowid;

-- name: ListTrackAssetPaths :many
SELECT analysis_uuid, path FROM assets WHERE track_uuid = ? ORDER BY rowid;

-- name: InsertPlaylist :exec
INSERT INTO playlists (catalog_uuid, ext, folder, kind, name, parent_uuid, position, uuid) VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListPlaylists :many
SELECT * FROM playlists ORDER BY rowid;

-- name: InsertPlaylistItem :exec
INSERT INTO playlist_items (cue_uuid, playlist_uuid, position, track_uuid) VALUES (?, ?, ?, ?);

-- name: ListPlaylistItems :many
SELECT * FROM playlist_items ORDER BY rowid;
