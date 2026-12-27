CREATE TEMP VIEW catalogs AS
SELECT rowid AS rowid, strftime('%Y-%m-%dT%H:%M:%fZ', created_at) AS created_at, kind, name, source_audio_path,
  source_audio_sha256, source_uri, strftime('%Y-%m-%dT%H:%M:%fZ', updated_at) AS updated_at, uuid
FROM main.catalogs;

CREATE TEMP VIEW catalog_files AS
SELECT rowid AS rowid, catalog_uuid, data, strftime('%Y-%m-%dT%H:%M:%fZ', imported_at) AS imported_at, kind, path,
  sha256, size_bytes, printf('00000000-0000-8000-8003-%012x', id) AS uuid
FROM main.catalog_files;

-- LIMIT -1 keeps SQLite from inlining the view, so that it indexes the made-up uuid instead of scanning for each join.
CREATE TEMP VIEW artists AS
SELECT rowid AS rowid, name, printf('00000000-0000-8000-8001-%012x', id) AS uuid
FROM main.artists
LIMIT -1;

CREATE TEMP VIEW albums AS
SELECT rowid AS rowid, CASE WHEN artist_id IS NOT NULL THEN printf('00000000-0000-8000-8001-%012x', artist_id) END AS artist_uuid,
  name, printf('00000000-0000-8000-8002-%012x', id) AS uuid
FROM main.albums
LIMIT -1;

CREATE TEMP VIEW tracks AS
SELECT rowid AS rowid, strftime('%Y-%m-%dT%H:%M:%fZ', date_added) AS added_at,
  CASE WHEN album_id IS NOT NULL THEN printf('00000000-0000-8000-8002-%012x', album_id) END AS album_uuid,
  CASE WHEN artist_id IS NOT NULL THEN printf('00000000-0000-8000-8001-%012x', artist_id) END AS artist_uuid,
  bitrate, tempo AS bpm_100, color, comment,
  CASE WHEN composer_id IS NOT NULL THEN printf('00000000-0000-8000-8001-%012x', composer_id) END AS composer_uuid,
  NULL AS disc_count, disc_number, duration, file_name, file_path, file_size, genre, isrc, "key", mix_name,
  CASE WHEN original_artist_id IS NOT NULL THEN printf('00000000-0000-8000-8001-%012x', original_artist_id) END AS original_artist_uuid,
  play_count, rating, record_label,
  strftime('%Y-%m-%dT%H:%M:%fZ', CASE length(release_date) WHEN 4 THEN release_date || '-01-01' WHEN 7 THEN release_date || '-01' ELSE release_date END) AS released_at,
  CASE WHEN remixer_id IS NOT NULL THEN printf('00000000-0000-8000-8001-%012x', remixer_id) END AS remixer_uuid,
  sample_depth, sample_rate, title, NULL AS track_count, track_number, uuid, year
FROM main.tracks;

CREATE TEMP VIEW artwork_files AS
SELECT rowid AS rowid, data, file_index, kind, mime, path, provider, sha256, track_uuid
FROM main.artwork_files;

CREATE TEMP VIEW analyses AS
SELECT rowid AS rowid, strftime('%Y-%m-%dT%H:%M:%fZ', date) AS analyzed_at, audio_path, NULL AS bpm_100, NULL AS gain,
  NULL AS "key", NULL AS lufs, NULL AS peak, NULL AS phrase_end_beat, provider, selected, track_uuid, uuid, version
FROM main.analyses;

-- Waveform rows that aren't waveforms in version 2 are kept as files of the analysis.
CREATE TEMP VIEW analysis_files AS
SELECT f.rowid AS rowid, a.uuid AS analysis_uuid, f.data,
  CASE f.kind WHEN 'dat' THEN 'DAT' WHEN 'ext' THEN 'EXT' WHEN 'twoex' THEN '2EX' ELSE f.kind END AS kind, f.path, f.sha256
FROM main.analysis_files f JOIN main.analyses a ON a.id = f.analysis_id
UNION ALL
SELECT w.rowid AS rowid, a.uuid AS analysis_uuid, w.data, w.kind, NULL AS path, NULL AS sha256
FROM main.waveforms w JOIN main.analyses a ON a.id = w.analysis_id
WHERE w.kind IN ('pqt2_raw', 'pssi_raw', 'three_band_scales');

CREATE TEMP VIEW beats AS
SELECT b.rowid AS rowid, a.uuid AS analysis_uuid, (
    SELECT json_group_array(json_array(value ->> 0, value ->> 1, value ->> 2, (value ->> 2) * 1000) ORDER BY key)
    FROM json_each(b.beats_json)
  ) AS beats_json
FROM main.beats b JOIN main.analyses a ON a.id = b.analysis_id;

CREATE TEMP VIEW cues AS
SELECT c.rowid AS rowid, a.uuid AS analysis_uuid, c.color_blue, c.color_code, c.color_green, c.color_id, c.color_red,
  c.comment, c.cue_index, c.hot_cue,
  CASE WHEN c.kind NOT IN ('cue', 'loop') THEN c.kind WHEN c.hot_cue > 0 THEN 'hot_cue' ELSE 'memory_cue' END AS kind,
  c.list_type, c.loop_denominator, c.loop_numerator, c.loop_time_ms, c.source, c.time_ms
FROM main.cues c JOIN main.analyses a ON a.id = c.analysis_id;

CREATE TEMP VIEW phrases AS
SELECT p.rowid AS rowid, a.uuid AS analysis_uuid, p.beat, p."index", p.kind, p.kind_code, p.mood, p.mood_code,
  p.phrase_index, p.variant_1, p.variant_2, p.variant_3
FROM main.phrases p JOIN main.analyses a ON a.id = p.analysis_id;

CREATE TEMP VIEW vbr_info AS
SELECT v.rowid AS rowid, a.uuid AS analysis_uuid, v.entries, v.entry_count
FROM main.vbr_info v JOIN main.analyses a ON a.id = v.analysis_id;

CREATE TEMP VIEW waveforms AS
SELECT w.rowid AS rowid, a.uuid AS analysis_uuid, w.data, w.entry_bytes, w.entry_count,
  CASE w.kind
    WHEN 'mono_preview' THEN 'PWAV'
    WHEN 'mono_tiny_preview' THEN 'PWV2'
    WHEN 'mono_detail' THEN 'PWV3'
    WHEN 'color_preview' THEN 'PWV4'
    WHEN 'color_detail' THEN 'PWV5'
    WHEN 'three_band_preview' THEN 'PWV6'
    WHEN 'three_band_detail' THEN 'PWV7'
    ELSE w.kind
  END AS kind, w.rate, w.source, w.waveform_id, NULL AS data_packed
FROM main.waveforms w JOIN main.analyses a ON a.id = w.analysis_id
WHERE w.kind IS NULL OR w.kind NOT IN ('pqt2_raw', 'pssi_raw', 'three_band_scales');

-- DEADCA7 left the path of an observation out when it was the track's own.
CREATE TEMP VIEW catalog_tracks AS
SELECT c.rowid AS rowid, strftime('%Y-%m-%dT%H:%M:%fZ', c.added_at) AS added_at, c.album, c.album_artist, c.artist,
  c.audio_fingerprint, c.audio_sha256, c.bitrate, c.tempo AS bpm_100, c.catalog_uuid, c.color, c.comment, c.composer,
  NULL AS disc_count, c.disc_number, c.duration, c.external_ids, coalesce(c.file_name, t.file_name) AS file_name,
  coalesce(c.file_path, t.file_path) AS file_path, c.file_sha256, c.file_size, c.file_uri, c.genre, c.isrc, c."key",
  c.mix_name, strftime('%Y-%m-%dT%H:%M:%fZ', c.observed_at) AS observed_at, c.original_artist, c.play_count, c.provider,
  c.rating, c.record_label,
  strftime('%Y-%m-%dT%H:%M:%fZ', CASE length(c.release_date) WHEN 4 THEN c.release_date || '-01-01' WHEN 7 THEN c.release_date || '-01' ELSE c.release_date END) AS released_at,
  c.remixer, c.sample_depth, c.sample_rate, c.title, NULL AS track_count, c.track_number, c.track_uuid, c.uuid, c.year
FROM main.catalog_tracks c JOIN main.tracks t ON t.uuid = c.track_uuid;

CREATE TEMP VIEW catalog_playlists AS
SELECT rowid AS rowid, catalog_uuid, NULL AS file_modified_at, NULL AS file_path, kind, name, parent_uuid, position, uuid
FROM main.catalog_playlists;

CREATE TEMP VIEW catalog_playlist_tracks AS
SELECT rowid AS rowid, catalog_track_uuid, catalog_uuid, playlist_uuid, position
FROM main.catalog_playlist_tracks;

CREATE TEMP VIEW activities AS
SELECT rowid AS rowid, strftime('%Y-%m-%dT%H:%M:%fZ', applied_at) AS applied_at, artifact_uri,
  strftime('%Y-%m-%dT%H:%M:%fZ', created_at) AS created_at, dest_json, error, operation,
  CASE WHEN json_valid(plan_json) THEN plan_json -> '$.request.options' END AS options_json,
  CASE src_json WHEN 'null' THEN '[]' ELSE src_json END AS src_json,
  status, summary_json, strftime('%Y-%m-%dT%H:%M:%fZ', undone_at) AS undone_at, uuid
FROM main.activities;

CREATE TEMP VIEW activity_changes AS
SELECT rowid AS rowid, action, activity_uuid, after_json, before_json, change_index, key_json, table_name
FROM main.activity_changes;
