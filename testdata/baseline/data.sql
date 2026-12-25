INSERT INTO artists(uuid, name) VALUES
  ('00000000-0000-7000-8000-00000000a001', 'Artist'),
  ('00000000-0000-7000-8000-00000000a002', 'Composer');
INSERT INTO albums(uuid, artist_uuid, name) VALUES
  ('00000000-0000-7000-8000-00000000b001', '00000000-0000-7000-8000-00000000a001', 'Album');
INSERT INTO tracks(uuid, artist_uuid, album_uuid, composer_uuid, title, file_name, file_path, file_size, bpm_100, duration, "key", added_at, released_at) VALUES
  ('00000000-0000-7000-8000-00000000c001', '00000000-0000-7000-8000-00000000a001', '00000000-0000-7000-8000-00000000b001', '00000000-0000-7000-8000-00000000a002',
   'Track', 'Track.mp3', 'Artist/Album/Track.mp3', 8, 12345, 180, '7A', '2026-11-29T12:00:00.000Z', '2026-01-01T00:00:00.000Z');
INSERT INTO catalogs(uuid, kind, name, source_uri) VALUES
  ('00000000-0000-7000-8000-00000000d001', 'rekordbox_export', 'Source', 'rekordbox-usb://source');
INSERT INTO catalog_tracks(uuid, catalog_uuid, track_uuid, provider, file_path, file_uri, title, external_ids) VALUES
  ('00000000-0000-7000-8000-00000000e001', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000c001', 'rekordbox',
   '/Contents/original.mp3', 'rekordbox-usb://source/Contents/original.mp3', 'Original title', '{"content_id":"17"}');
INSERT INTO catalog_tracks(uuid, catalog_uuid, track_uuid, provider, title) VALUES
  ('00000000-0000-7000-8000-00000000e002', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000c001', 'rekordbox', 'Duplicate observation');
INSERT INTO catalog_playlists(uuid, catalog_uuid, kind, name, parent_uuid, position) VALUES
  ('00000000-0000-7000-8000-00000000f001', '00000000-0000-7000-8000-00000000d001', 'folder', 'Folder', NULL, 0),
  ('00000000-0000-7000-8000-00000000f002', '00000000-0000-7000-8000-00000000d001', 'playlist', 'Playlist', '00000000-0000-7000-8000-00000000f001', 0);
INSERT INTO catalog_playlist_tracks(catalog_track_uuid, catalog_uuid, playlist_uuid, position) VALUES
  ('00000000-0000-7000-8000-00000000e001', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000f002', 0),
  ('00000000-0000-7000-8000-00000000e002', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000f002', 1),
  ('00000000-0000-7000-8000-00000000e001', '00000000-0000-7000-8000-00000000d001', '00000000-0000-7000-8000-00000000f002', 2);
INSERT INTO analyses(uuid, track_uuid, provider, selected, analyzed_at, bpm_100, "key", lufs, peak, gain, phrase_end_beat) VALUES
  ('00000000-0000-7000-8000-000000001001', '00000000-0000-7000-8000-00000000c001', 'rekordbox', 1, '2026-11-29T12:00:00.000Z', 12345, '7A', -11.68, 1.0, 1.2133527, 307),
  ('00000000-0000-7000-8000-000000001002', '00000000-0000-7000-8000-00000000c001', 'other', 0, NULL, 12350, '8A', NULL, NULL, NULL, NULL);
INSERT INTO cues(analysis_uuid, cue_index, kind, time_ms, comment) VALUES
  ('00000000-0000-7000-8000-000000001001', 0, 'hot_cue', 1234, 'Keep me');
INSERT INTO beats(analysis_uuid, beats_json) VALUES
  ('00000000-0000-7000-8000-000000001001', '[[1,12345,0,0],[2,12345,486,487026]]');
INSERT INTO waveforms(analysis_uuid, waveform_id, kind, data) VALUES
  ('00000000-0000-7000-8000-000000001001', 0, 'preview', X'0123ABCD');
INSERT INTO phrases(analysis_uuid, phrase_index, beat, kind) VALUES
  ('00000000-0000-7000-8000-000000001001', 0, 1, 'intro');
INSERT INTO vbr_info(analysis_uuid, entries, entry_count) VALUES
  ('00000000-0000-7000-8000-000000001001', X'01020304', 1);
INSERT INTO artwork_files(track_uuid, file_index, data, mime) VALUES
  ('00000000-0000-7000-8000-00000000c001', 0, X'FFD8FFD9', 'image/jpeg');
INSERT INTO analysis_files(analysis_uuid, kind, path, data) VALUES
  ('00000000-0000-7000-8000-000000001001', 'DAT', 'ANLZ.DAT', X'010203');
INSERT INTO catalog_files(uuid, catalog_uuid, kind, path, data, sha256, size_bytes, imported_at) VALUES
  ('00000000-0000-7000-8000-000000002001', '00000000-0000-7000-8000-00000000d001', 'pdb', 'export.pdb', X'040506', 'fixture', 3, '2026-11-29T12:00:00.000Z');
INSERT INTO activities(uuid, operation, status, created_at, applied_at, src_json, dest_json, options_json, summary_json) VALUES
  ('00000000-0000-7000-8000-000000003001', 'update', 'applied', '2026-11-29T12:00:00.000Z', '2026-11-29T12:00:00.000Z', '[]',
   '{"kind":"track","uri":"","uuid":"00000000-0000-7000-8000-00000000c001"}', '{"action":"edit"}', '{"changes":1,"tables":{"tracks":1}}');
INSERT INTO activity_changes(activity_uuid, change_index, action, table_name, key_json, before_json, after_json) VALUES
  ('00000000-0000-7000-8000-000000003001', 0, 'update', 'tracks', '{"uuid":"00000000-0000-7000-8000-00000000c001"}', '{"title":"Old"}', '{"title":"Track"}');
