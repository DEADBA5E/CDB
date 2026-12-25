INSERT INTO catalogs(id, uuid, kind, name, source_uri, created_at) VALUES
  (1, '00000000-0000-7000-8000-00000000d001', 'deadca7', 'DEADCA7', 'deadca7://catalog', '2026-10-12T21:49:25Z');
INSERT INTO artists(id, name) VALUES (1, 'Artist'), (26, 'Composer');
INSERT INTO albums(id, artist_id, name) VALUES (1, 1, 'Album'), (2, NULL, 'Compilation');
INSERT INTO tracks(uuid, artist_id, album_id, composer_id, title, file_name, file_path, tempo, "key", date_added, release_date) VALUES
  ('00000000-0000-7000-8000-00000000c001', 1, 1, 26, 'Track', 'Track.aiff', '/Music/Track.aiff', 12400, '7A', '2026-10-15T23:03:52Z', '2004'),
  ('00000000-0000-7000-8000-00000000c002', NULL, NULL, NULL, 'Untagged', 'Untagged.aiff', '/Music/Untagged.aiff', NULL, NULL, '2026-10-15', '');
INSERT INTO artwork_files(track_uuid, file_index, data, mime) VALUES ('00000000-0000-7000-8000-00000000c001', 0, X'FFD8FFD9', 'image/jpeg');
INSERT INTO analyses(id, uuid, track_uuid, provider, selected, date) VALUES
  (7, '00000000-0000-7000-8000-000000001001', '00000000-0000-7000-8000-00000000c001', 'deadca7', 1, '2026-10-15T23:04:18Z');
INSERT INTO analysis_files(analysis_id, kind, data) VALUES (7, 'grid', X'7B7D'), (7, 'dat', X'01'), (7, 'ext', X'02'), (7, 'twoex', X'03');
INSERT INTO beats(analysis_id, beats_json) VALUES (7, '[[1,12400,2],[2,12400,486]]');
INSERT INTO cues(analysis_id, cue_index, kind, hot_cue, time_ms, loop_time_ms) VALUES
  (7, 0, 'cue', 1, 30970, NULL),
  (7, 1, 'cue', NULL, 61938, NULL),
  (7, 2, 'loop', 2, 92906, 94842);
INSERT INTO phrases(analysis_id, phrase_index, beat, kind) VALUES (7, 0, 1, 'intro');
INSERT INTO vbr_info(analysis_id, entries, entry_count) VALUES (7, X'01020304', 1);
INSERT INTO waveforms(analysis_id, waveform_id, kind, data) VALUES
  (7, 1, 'mono_preview', X'01'), (7, 2, 'mono_tiny_preview', X'02'), (7, 3, 'mono_detail', X'03'), (7, 4, 'color_preview', X'04'),
  (7, 5, 'color_detail', X'05'), (7, 6, 'three_band_preview', X'06'), (7, 7, 'three_band_detail', X'07'), (7, 8, 'three_band_scales', X'08');
INSERT INTO catalog_tracks(uuid, catalog_uuid, track_uuid, provider, file_uri, observed_at) VALUES
  ('00000000-0000-7000-8000-00000000e001', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000c001', 'deadca7', 'file:///Music/Track.aiff', '2026-10-15T23:03:52Z');
INSERT INTO catalog_playlists(uuid, catalog_uuid, kind, name) VALUES
  ('00000000-0000-7000-8000-00000000f001', '00000000-0000-7000-8000-00000000d001', 'playlist', 'Import');
INSERT INTO catalog_playlist_tracks(catalog_track_uuid, catalog_uuid, playlist_uuid, position) VALUES
  ('00000000-0000-7000-8000-00000000e001', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000f001', 0);
INSERT INTO catalog_files(catalog_uuid, kind, path, data, sha256, size_bytes, imported_at) VALUES
  ('00000000-0000-7000-8000-00000000d001', 'pdb', 'export.pdb', X'040506', 'fixture', 3, '2026-10-12');
INSERT INTO activities(uuid, operation, status, created_at, applied_at, src_json, dest_json, plan_json) VALUES
  ('00000000-0000-7000-8000-000000003001', 'update', 'applied', '2026-10-15T23:04:18Z', '2026-10-15T23:04:18Z', 'null',
   '{"kind":"track","uri":"","uuid":"00000000-0000-7000-8000-00000000c001"}', '{"request":{"options":{"action":"analyze","provider":"deadca7"}}}');
INSERT INTO activity_changes(activity_uuid, change_index, action, table_name, key_json) VALUES
  ('00000000-0000-7000-8000-000000003001', 0, 'insert', 'analyses', '{"id":7}');
