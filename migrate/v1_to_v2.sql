-- Copies a version 1 library, attached as v1, into a new version 2 one. Run it in a transaction.

-- Version 1 has integer IDs here, which mean nothing outside the file, so each row gets a UUIDv7.
CREATE TEMP TABLE new_uuids (id INTEGER NOT NULL, kind TEXT NOT NULL, uuid TEXT NOT NULL, PRIMARY KEY (kind, id)) WITHOUT ROWID;
INSERT INTO new_uuids (id, kind, uuid)
SELECT id, kind,
  lower(substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(r, 1, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(r, 4, 3) || '-' || substr(r, 7, 12))
FROM (
  SELECT id, kind, printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t, hex(randomblob(9)) AS r
  FROM (
    SELECT id, 'albums' AS kind FROM v1.albums
    UNION ALL SELECT id, 'artists' FROM v1.artists
    UNION ALL SELECT id, 'catalog_files' FROM v1.catalog_files
  )
);

-- The main catalog keeps the UUID that the new file has. In version 1 it is always 'main'.
UPDATE catalogs SET (created_at, name, updated_at) = (
  SELECT strftime('%Y-%m-%dT%H:%M:%fZ', created_at), name, strftime('%Y-%m-%dT%H:%M:%fZ', updated_at)
  FROM v1.catalogs WHERE kind = 'main'
);
INSERT INTO catalogs (created_at, kind, name, source_audio_path, source_audio_sha256, source_uri, updated_at, uuid)
SELECT strftime('%Y-%m-%dT%H:%M:%fZ', created_at), kind, name, source_audio_path, source_audio_sha256, source_uri,
  strftime('%Y-%m-%dT%H:%M:%fZ', updated_at), uuid
FROM v1.catalogs
WHERE kind IS NOT 'main'
ORDER BY rowid;

INSERT INTO catalog_files (catalog_uuid, data, imported_at, kind, path, sha256, size_bytes, uuid)
SELECT CASE catalog_uuid WHEN 'main' THEN (SELECT uuid FROM catalogs WHERE kind = 'main') ELSE catalog_uuid END,
  data, strftime('%Y-%m-%dT%H:%M:%fZ', imported_at) AS imported_at, kind, path,
  sha256, size_bytes, (SELECT uuid FROM temp.new_uuids WHERE kind = 'catalog_files' AND id = v1.catalog_files.id) AS uuid
FROM v1.catalog_files
ORDER BY rowid;

INSERT INTO artists (name, uuid)
SELECT name, (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = v1.artists.id) AS uuid
FROM v1.artists
ORDER BY rowid;

INSERT INTO albums (artist_uuid, name, uuid)
SELECT (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = artist_id) AS artist_uuid,
  name, (SELECT uuid FROM temp.new_uuids WHERE kind = 'albums' AND id = v1.albums.id) AS uuid
FROM v1.albums
ORDER BY rowid;

INSERT INTO tracks (added_at, album_uuid, artist_uuid, bitrate, bpm_100, color, comment, composer_uuid, disc_number,
  duration, file_name, file_path, file_size, genre, isrc, "key", mix_name, original_artist_uuid, play_count, rating,
  record_label, released_at, remixer_uuid, sample_depth, sample_rate, title, track_number, uuid, year)
SELECT strftime('%Y-%m-%dT%H:%M:%fZ', date_added) AS added_at,
  (SELECT uuid FROM temp.new_uuids WHERE kind = 'albums' AND id = album_id) AS album_uuid,
  (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = artist_id) AS artist_uuid,
  bitrate, tempo AS bpm_100, color, comment,
  (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = composer_id) AS composer_uuid,
  disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name,
  (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = original_artist_id) AS original_artist_uuid,
  play_count, rating, record_label,
  strftime('%Y-%m-%dT%H:%M:%fZ', CASE length(release_date) WHEN 4 THEN release_date || '-01-01' WHEN 7 THEN release_date || '-01' ELSE release_date END) AS released_at,
  (SELECT uuid FROM temp.new_uuids WHERE kind = 'artists' AND id = remixer_id) AS remixer_uuid,
  sample_depth, sample_rate, title, track_number, uuid, year
FROM v1.tracks
ORDER BY rowid;

INSERT INTO artwork_files (data, file_index, kind, mime, path, provider, sha256, track_uuid)
SELECT data, file_index, kind, mime, path, provider, sha256, track_uuid
FROM v1.artwork_files
ORDER BY rowid;

INSERT INTO analyses (analyzed_at, audio_path, provider, selected, track_uuid, uuid, version)
SELECT strftime('%Y-%m-%dT%H:%M:%fZ', date) AS analyzed_at, audio_path, provider, selected, track_uuid, uuid, version
FROM v1.analyses
ORDER BY rowid;

-- Waveform rows that aren't waveforms in version 2 are kept as files of the analysis. An analysis can
-- have several of one kind in version 1 but not in version 2, so the later ones are numbered: pssi_raw_2.
INSERT INTO analysis_files (analysis_uuid, data, kind, path, sha256)
SELECT analysis_uuid, data, CASE n WHEN 1 THEN kind ELSE kind || '_' || n END AS kind, path, sha256
FROM (
  SELECT analysis_uuid, data, kind, path, sha256, waveform_id,
    row_number() OVER (PARTITION BY analysis_uuid, kind ORDER BY waveform_id) AS n
  FROM (
    SELECT a.uuid AS analysis_uuid, f.data,
      CASE f.kind WHEN 'dat' THEN 'DAT' WHEN 'ext' THEN 'EXT' WHEN 'twoex' THEN '2EX' ELSE f.kind END AS kind,
      f.path, f.sha256, NULL AS waveform_id
    FROM v1.analysis_files f JOIN v1.analyses a ON a.id = f.analysis_id
    UNION ALL
    SELECT a.uuid AS analysis_uuid, w.data, w.kind, NULL AS path, NULL AS sha256, w.waveform_id
    FROM v1.waveforms w JOIN v1.analyses a ON a.id = w.analysis_id
    WHERE w.kind IN ('pqt2_raw', 'pssi_raw', 'three_band_scales')
  )
)
ORDER BY analysis_uuid, waveform_id;

INSERT INTO beats (analysis_uuid, beats_json)
SELECT a.uuid AS analysis_uuid, (
    SELECT json_group_array(json_array(value ->> 0, value ->> 1, value ->> 2, (value ->> 2) * 1000) ORDER BY key)
    FROM json_each(b.beats_json)
  ) AS beats_json
FROM v1.beats b JOIN v1.analyses a ON a.id = b.analysis_id
ORDER BY b.rowid;

INSERT INTO cues (analysis_uuid, color_blue, color_code, color_green, color_id, color_red, comment, cue_index,
  hot_cue, kind, list_type, loop_denominator, loop_numerator, loop_time_ms, source, time_ms)
SELECT a.uuid AS analysis_uuid, c.color_blue, c.color_code, c.color_green, c.color_id, c.color_red,
  c.comment, c.cue_index, c.hot_cue,
  CASE WHEN c.kind NOT IN ('cue', 'loop') THEN c.kind WHEN c.hot_cue > 0 THEN 'hot_cue' ELSE 'memory_cue' END AS kind,
  c.list_type, c.loop_denominator, c.loop_numerator, c.loop_time_ms, c.source, c.time_ms
FROM v1.cues c JOIN v1.analyses a ON a.id = c.analysis_id
ORDER BY c.rowid;

INSERT INTO phrases (analysis_uuid, beat, "index", kind, kind_code, mood, mood_code, phrase_index, variant_1,
  variant_2, variant_3)
SELECT a.uuid AS analysis_uuid, p.beat, p."index", p.kind, p.kind_code, p.mood, p.mood_code,
  p.phrase_index, p.variant_1, p.variant_2, p.variant_3
FROM v1.phrases p JOIN v1.analyses a ON a.id = p.analysis_id
ORDER BY p.rowid;

INSERT INTO vbr_info (analysis_uuid, entries, entry_count)
SELECT a.uuid AS analysis_uuid, v.entries, v.entry_count
FROM v1.vbr_info v JOIN v1.analyses a ON a.id = v.analysis_id
ORDER BY v.rowid;

INSERT INTO waveforms (analysis_uuid, data, entry_bytes, entry_count, kind, rate, source, waveform_id)
SELECT a.uuid AS analysis_uuid, w.data, w.entry_bytes, w.entry_count,
  CASE w.kind
    WHEN 'mono_preview' THEN 'PWAV'
    WHEN 'mono_tiny_preview' THEN 'PWV2'
    WHEN 'mono_detail' THEN 'PWV3'
    WHEN 'color_preview' THEN 'PWV4'
    WHEN 'color_detail' THEN 'PWV5'
    WHEN 'three_band_preview' THEN 'PWV6'
    WHEN 'three_band_detail' THEN 'PWV7'
    ELSE w.kind
  END AS kind, w.rate, w.source, w.waveform_id
FROM v1.waveforms w JOIN v1.analyses a ON a.id = w.analysis_id
WHERE w.kind IS NULL OR w.kind NOT IN ('pqt2_raw', 'pssi_raw', 'three_band_scales')
ORDER BY w.rowid;

-- DEADCA7 left the path of an observation out when it was the track's own.
INSERT INTO catalog_tracks (added_at, album, album_artist, artist, audio_fingerprint, audio_sha256, bitrate, bpm_100,
  catalog_uuid, color, comment, composer, disc_number, duration, external_ids, file_name, file_path, file_sha256,
  file_size, file_uri, genre, isrc, "key", mix_name, observed_at, original_artist, play_count, provider, rating,
  record_label, released_at, remixer, sample_depth, sample_rate, title, track_number, track_uuid, uuid, year)
SELECT strftime('%Y-%m-%dT%H:%M:%fZ', c.added_at) AS added_at, c.album, c.album_artist, c.artist,
  c.audio_fingerprint, c.audio_sha256, c.bitrate, c.tempo AS bpm_100,
  CASE c.catalog_uuid WHEN 'main' THEN (SELECT uuid FROM catalogs WHERE kind = 'main') ELSE c.catalog_uuid END,
  c.color, c.comment, c.composer,
  c.disc_number, c.duration, c.external_ids, coalesce(c.file_name, t.file_name) AS file_name,
  coalesce(c.file_path, t.file_path) AS file_path, c.file_sha256, c.file_size, c.file_uri, c.genre, c.isrc, c."key",
  c.mix_name, strftime('%Y-%m-%dT%H:%M:%fZ', c.observed_at) AS observed_at, c.original_artist, c.play_count, c.provider,
  c.rating, c.record_label,
  strftime('%Y-%m-%dT%H:%M:%fZ', CASE length(c.release_date) WHEN 4 THEN c.release_date || '-01-01' WHEN 7 THEN c.release_date || '-01' ELSE c.release_date END) AS released_at,
  c.remixer, c.sample_depth, c.sample_rate, c.title, c.track_number, c.track_uuid, c.uuid, c.year
FROM v1.catalog_tracks c JOIN v1.tracks t ON t.uuid = c.track_uuid
ORDER BY c.rowid;

INSERT INTO catalog_playlists (catalog_uuid, kind, name, parent_uuid, position, uuid)
SELECT CASE catalog_uuid WHEN 'main' THEN (SELECT uuid FROM catalogs WHERE kind = 'main') ELSE catalog_uuid END,
  kind, name, parent_uuid, position, uuid
FROM v1.catalog_playlists
ORDER BY rowid;

INSERT INTO catalog_playlist_tracks (catalog_track_uuid, catalog_uuid, playlist_uuid, position)
SELECT catalog_track_uuid,
  CASE catalog_uuid WHEN 'main' THEN (SELECT uuid FROM catalogs WHERE kind = 'main') ELSE catalog_uuid END,
  playlist_uuid, position
FROM v1.catalog_playlist_tracks
ORDER BY rowid;

INSERT INTO activities (applied_at, artifact_uri, created_at, dest_json, error, operation, options_json, src_json,
  status, summary_json, undone_at, uuid)
SELECT strftime('%Y-%m-%dT%H:%M:%fZ', applied_at) AS applied_at, artifact_uri,
  strftime('%Y-%m-%dT%H:%M:%fZ', created_at) AS created_at, dest_json, error, operation,
  CASE WHEN json_valid(plan_json) THEN plan_json -> '$.request.options' END AS options_json,
  CASE src_json WHEN 'null' THEN '[]' ELSE src_json END AS src_json,
  status, summary_json, strftime('%Y-%m-%dT%H:%M:%fZ', undone_at) AS undone_at, uuid
FROM v1.activities
ORDER BY rowid;
