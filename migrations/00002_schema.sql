-- +goose Up
PRAGMA user_version = 2;

CREATE TABLE catalogs ( -- The file itself, as the main catalog, and each source it was built from.
  created_at DATETIME, -- When the catalog was created.
  kind TEXT NOT NULL, -- main for the file itself, else the source type, such as folder, file or onelibrary.
  name TEXT, -- Catalog name.
  source_audio_path TEXT, -- Audio file a track-local source describes.
  source_audio_sha256 TEXT, -- SHA-256 hash of that audio file.
  source_uri TEXT, -- Where the source came from; unique within the file.
  updated_at DATETIME, -- When the catalog was last updated.
  uuid TEXT NOT NULL PRIMARY KEY, -- Catalog identifier.
  CHECK (kind IS NOT 'main' OR (source_uri IS NULL AND source_audio_path IS NULL AND source_audio_sha256 IS NULL))
);
CREATE UNIQUE INDEX catalogs_main_unique ON catalogs(kind) WHERE kind = 'main';
CREATE UNIQUE INDEX catalogs_source_uri_unique ON catalogs(source_uri) WHERE source_uri IS NOT NULL;

-- The main catalog represents this database. Its UUIDv7 is generated here so any SQLite client can create a valid file.
INSERT INTO catalogs (kind, name, uuid)
SELECT
  'main',
  'main',
  lower(
    substr(t, 1, 8) || '-' || substr(t, 9, 4) || '-7' || substr(r, 1, 3) || '-' ||
    substr('89ab', 1 + abs(random()) % 4, 1) || substr(r, 4, 3) || '-' || substr(r, 7, 12)
  )
FROM (
  SELECT
    printf('%012x', CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)) AS t,
    hex(randomblob(9)) AS r
);

CREATE TABLE catalog_files ( -- Snapshots of the original database files of a source.
  catalog_uuid TEXT NOT NULL REFERENCES catalogs(uuid) ON DELETE CASCADE, -- Catalog the file came from.
  data BLOB NOT NULL, -- File contents.
  imported_at DATETIME, -- When the file was captured.
  kind TEXT NOT NULL, -- Source file type, such as pdb.
  path TEXT NOT NULL, -- Path of the file in the source.
  sha256 TEXT NOT NULL, -- SHA-256 hash of data.
  size_bytes INTEGER NOT NULL, -- Size of data in bytes.
  uuid TEXT NOT NULL PRIMARY KEY -- File snapshot identifier.
);
CREATE UNIQUE INDEX catalog_files_unique_version ON catalog_files(catalog_uuid, kind, path, sha256);
CREATE INDEX catalog_files_catalog ON catalog_files(catalog_uuid);

CREATE TABLE artists ( -- Artist names used by tracks and albums.
  name TEXT, -- Artist name.
  uuid TEXT NOT NULL PRIMARY KEY -- Artist identifier.
);

CREATE TABLE albums ( -- Albums and their artists.
  artist_uuid TEXT REFERENCES artists(uuid), -- Album artist, when known.
  name TEXT, -- Album name.
  uuid TEXT NOT NULL PRIMARY KEY -- Album identifier.
);
CREATE INDEX albums_artist_uuid ON albums(artist_uuid);

CREATE TABLE tracks ( -- Canonical tracks, shared by every source that has them.
  added_at DATETIME, -- When the source added the track.
  album_uuid TEXT REFERENCES albums(uuid), -- Album for the track, when known.
  artist_uuid TEXT REFERENCES artists(uuid), -- Primary artist for the track, when known.
  bitrate INTEGER, -- Audio bitrate in kbps.
  bpm_100 INTEGER, -- Tempo from the file or its source: BPM multiplied by 100. Used when the selected analysis has none.
  color TEXT, -- Track color tag.
  comment TEXT, -- Freeform track comment tag.
  composer_uuid TEXT REFERENCES artists(uuid), -- Composer artist, when known.
  disc_number INTEGER, -- Disc number within a multi-disc release.
  duration INTEGER, -- Track duration in seconds.
  file_name TEXT, -- Basename of file_path.
  file_path TEXT, -- Path relative to the content root; does not imply the file exists.
  file_size INTEGER, -- Source file size in bytes.
  genre TEXT, -- Track genre tag.
  isrc TEXT, -- Canonical ISRC, when promoted from source metadata.
  "key" TEXT CHECK ("key" IS NULL OR "key" IN (
    '1A', '2A', '3A', '4A', '5A', '6A', '7A', '8A', '9A', '10A', '11A', '12A',
    '1B', '2B', '3B', '4B', '5B', '6B', '7B', '8B', '9B', '10B', '11B', '12B'
  )), -- Camelot key from the file or its source. Used when the selected analysis has none.
  mix_name TEXT, -- Mix, subtitle, or version tag.
  original_artist_uuid TEXT REFERENCES artists(uuid), -- Original artist, when known.
  play_count INTEGER, -- Source play count.
  rating INTEGER, -- Source rating value.
  record_label TEXT, -- Track record label tag.
  released_at DATETIME, -- Release date tag.
  remixer_uuid TEXT REFERENCES artists(uuid), -- Remixer artist, when known.
  sample_depth INTEGER, -- Audio sample depth in bits.
  sample_rate INTEGER, -- Audio sample rate in hertz.
  title TEXT, -- Track title.
  track_number INTEGER, -- Track number within the release.
  uuid TEXT NOT NULL PRIMARY KEY, -- Stable canonical track identifier.
  year INTEGER -- Release year.
);
CREATE INDEX tracks_album_uuid ON tracks(album_uuid);
CREATE INDEX tracks_artist_uuid ON tracks(artist_uuid);
CREATE INDEX tracks_composer_uuid ON tracks(composer_uuid);
CREATE INDEX tracks_original_artist_uuid ON tracks(original_artist_uuid);
CREATE INDEX tracks_remixer_uuid ON tracks(remixer_uuid);

CREATE TABLE artwork_files ( -- Artwork for a track, embedded or as a path.
  data BLOB, -- Artwork bytes. A cover embedded in an audio file is saved as a JPEG of at most 240 by 240 pixels, or as it is when it can't be decoded; the full one stays in the file.
  file_index INTEGER NOT NULL, -- Source artwork slot or stable ordering index for the track.
  kind TEXT, -- Artwork role, such as artwork or thumbnail.
  mime TEXT, -- Artwork MIME type.
  path TEXT, -- Source artwork file path.
  provider TEXT, -- Import provider that produced this artwork row.
  sha256 TEXT, -- SHA-256 hash of the artwork bytes, when available.
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE, -- Canonical track that owns this artwork file.
  PRIMARY KEY (track_uuid, file_index)
);

CREATE TABLE analyses ( -- Analysis runs of a track. A track can have several; at most one is selected.
  analyzed_at DATETIME, -- When the analysis ran.
  audio_path TEXT, -- The audio file the analysis read.
  bpm_100 INTEGER, -- The analysis's tempo: BPM multiplied by 100.
  gain REAL, -- Linear auto gain to reach -10 LUFS, `10^((-10 - lufs) / 20)`, as rekordbox stores it.
  "key" TEXT CHECK ("key" IS NULL OR "key" IN (
    '1A', '2A', '3A', '4A', '5A', '6A', '7A', '8A', '9A', '10A', '11A', '12A',
    '1B', '2B', '3B', '4B', '5B', '6B', '7B', '8B', '9B', '10B', '11B', '12B'
  )), -- The analysis's Camelot key.
  lufs REAL, -- Integrated loudness in LUFS (EBU R128).
  peak REAL, -- Sample peak, where full scale is 1.
  phrase_end_beat INTEGER, -- The beat that ends the last phrase in `phrases`.
  provider TEXT, -- What produced the analysis, such as `rekordbox` or `deadbea7`.
  selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1)), -- 1 for the analysis readers should use, else 0.
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid), -- The analyzed track.
  uuid TEXT NOT NULL PRIMARY KEY, -- Analysis identifier.
  version TEXT -- The provider's version.
);
CREATE UNIQUE INDEX analyses_track_selected_unique ON analyses(track_uuid) WHERE selected = 1;
CREATE INDEX analyses_track_provider ON analyses(track_uuid, provider);

CREATE TABLE analysis_files ( -- Original files of an analysis.
  analysis_uuid TEXT NOT NULL REFERENCES analyses(uuid), -- Analysis the file belongs to.
  data BLOB, -- File contents.
  kind TEXT NOT NULL, -- File type, such as DAT, EXT or 2EX for rekordbox ANLZ files.
  path TEXT, -- Path of the file in the source.
  sha256 TEXT, -- SHA-256 hash of data.
  PRIMARY KEY (analysis_uuid, kind)
);

CREATE TABLE beats ( -- The beat grid of an analysis.
  analysis_uuid TEXT NOT NULL PRIMARY KEY REFERENCES analyses(uuid), -- Analysis the beat grid belongs to.
  beats_json TEXT NOT NULL CHECK (json_valid(beats_json) AND json_type(beats_json) = 'array') -- JSON array of [beat_number, bpm_100, time_ms, time_us] beats; see Beat grids.
);

CREATE TABLE cues ( -- Cues and loops of an analysis.
  analysis_uuid TEXT NOT NULL REFERENCES analyses(uuid), -- Analysis the cue belongs to.
  color_blue INTEGER, -- Blue component of the cue color, 0 to 255.
  color_code INTEGER, -- Color of a hot cue: its index in rekordbox's palette, from 1.
  color_green INTEGER, -- Green component of the cue color, 0 to 255.
  color_id INTEGER, -- Color of a memory cue: 1 to 8, as track colors.
  color_red INTEGER, -- Red component of the cue color, 0 to 255.
  comment TEXT, -- Cue name or comment.
  cue_index INTEGER NOT NULL, -- Order of the cue within the analysis, from 0.
  hot_cue INTEGER, -- 1 to 3 for hot cues A to C and 5 to 9 for D to H, as in rekordbox; null or 0 for a memory cue.
  kind TEXT, -- Cue type, such as hot_cue or memory_cue.
  list_type INTEGER, -- ANLZ cue list: 0 for memory cues, 1 for hot cues.
  loop_denominator INTEGER, -- Denominator of the loop length in beats.
  loop_numerator INTEGER, -- Numerator of the loop length in beats.
  loop_time_ms INTEGER, -- Loop end in milliseconds from the start of the audio; null when not a loop.
  source TEXT, -- Where the cue was read from, such as rekordbox.
  time_ms INTEGER, -- Cue position in milliseconds from the start of the audio.
  PRIMARY KEY (analysis_uuid, cue_index)
);

CREATE TABLE phrases ( -- Song structure of an analysis.
  analysis_uuid TEXT NOT NULL REFERENCES analyses(uuid), -- Analysis the phrase belongs to.
  beat INTEGER, -- Beat the phrase starts on, counted from 1.
  "index" INTEGER, -- Phrase number from the source, as in ANLZ PSSI.
  kind TEXT, -- Phrase label, such as intro, up or chorus.
  kind_code INTEGER, -- ANLZ phrase kind; its meaning depends on mood_code.
  mood TEXT, -- Label for mood_code.
  mood_code INTEGER, -- ANLZ track mood: 1 high, 2 mid, 3 low.
  phrase_index INTEGER NOT NULL, -- Order of the phrase within the analysis, from 0.
  variant_1 INTEGER, -- ANLZ k1 flag, which picks a variant such as Intro 1 or Intro 2.
  variant_2 INTEGER, -- ANLZ k2 flag.
  variant_3 INTEGER, -- ANLZ k3 flag.
  PRIMARY KEY (analysis_uuid, phrase_index)
);

CREATE TABLE vbr_info ( -- Seek table for variable bitrate audio.
  analysis_uuid TEXT NOT NULL PRIMARY KEY REFERENCES analyses(uuid), -- Analysis the seek table belongs to.
  entries BLOB, -- Seek table as big-endian 32-bit integers, as in ANLZ PVBR.
  entry_count INTEGER -- Number of integers in entries.
);

CREATE TABLE waveforms ( -- Waveforms of an analysis.
  analysis_uuid TEXT NOT NULL REFERENCES analyses(uuid), -- Analysis the waveform belongs to.
  data BLOB, -- Entries of the ANLZ tag, without its header; see Waveforms.
  entry_bytes INTEGER, -- Bytes per entry.
  entry_count INTEGER, -- Number of entries.
  kind TEXT, -- ANLZ tag name, such as PWAV or PWV5; see Waveforms.
  rate INTEGER, -- Entries per second for a detail waveform; null or 0 for an overview.
  source TEXT, -- File the waveform was read from, such as dat, ext or twoex.
  waveform_id INTEGER NOT NULL, -- Identifies the waveform within the analysis.
  PRIMARY KEY (analysis_uuid, waveform_id)
);
CREATE INDEX waveforms_kind ON waveforms(kind, analysis_uuid, waveform_id);

CREATE TABLE catalog_tracks ( -- A source's own view of a track. Several can resolve to one canonical track.
  added_at DATETIME, -- Source catalog timestamp for when the track was added.
  album TEXT, -- Source-observed album name.
  album_artist TEXT, -- Source-observed album artist name.
  artist TEXT, -- Source-observed track artist name.
  audio_fingerprint TEXT, -- Optional decoded-audio fingerprint captured from the source observation, such as `flac-md5:` and the MD5 in a FLAC file's header.
  audio_sha256 TEXT, -- Optional decoded-audio hash captured from the source observation.
  bitrate INTEGER, -- Source-observed audio bitrate in kbps.
  bpm_100 INTEGER, -- Source-observed tempo: BPM multiplied by 100.
  catalog_uuid TEXT NOT NULL REFERENCES catalogs(uuid) ON DELETE CASCADE, -- Catalog that observed this track.
  color TEXT, -- Source-observed color label.
  comment TEXT, -- Source-observed track comment.
  composer TEXT, -- Source-observed composer name.
  disc_number INTEGER, -- Source-observed disc number.
  duration INTEGER, -- Source-observed duration in seconds.
  external_ids TEXT CHECK (external_ids IS NULL OR (json_valid(external_ids) AND json_type(external_ids) = 'object')), -- Provider-specific source identifiers as a JSON object.
  file_name TEXT, -- Source-observed audio file name.
  file_path TEXT, -- Source-observed audio file path.
  file_sha256 TEXT, -- Optional container file hash captured from the source observation.
  file_size INTEGER, -- Source-observed audio file size in bytes.
  file_uri TEXT, -- Source file URI as observed in the catalog; NULL when none was observed or, in a folder or file catalog, when the file was gone at the last import.
  genre TEXT, -- Source-observed genre.
  isrc TEXT, -- Source-observed ISRC, when available.
  "key" TEXT CHECK ("key" IS NULL OR "key" IN (
    '1A', '2A', '3A', '4A', '5A', '6A', '7A', '8A', '9A', '10A', '11A', '12A',
    '1B', '2B', '3B', '4B', '5B', '6B', '7B', '8B', '9B', '10B', '11B', '12B'
  )), -- Source-observed Camelot key.
  mix_name TEXT, -- Source-observed mix or version name.
  observed_at DATETIME, -- When this catalog observation was captured. It stays the same when a file changed but its audio didn't. An analysis older than its file's observation is out of date.
  original_artist TEXT, -- Source-observed original artist name.
  play_count INTEGER, -- Source-observed play count.
  provider TEXT NOT NULL, -- Import provider that produced this observation.
  rating INTEGER, -- Source-observed rating.
  record_label TEXT, -- Source-observed record label.
  released_at DATETIME, -- Source-observed release date.
  remixer TEXT, -- Source-observed remixer name.
  sample_depth INTEGER, -- Source-observed audio sample depth.
  sample_rate INTEGER, -- Source-observed audio sample rate.
  title TEXT, -- Source-observed track title.
  track_number INTEGER, -- Source-observed track number.
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE, -- Canonical track this source observation resolves to.
  uuid TEXT NOT NULL PRIMARY KEY, -- Stable catalog-track observation identifier.
  year INTEGER -- Source-observed release year.
);
CREATE INDEX catalog_tracks_catalog ON catalog_tracks(catalog_uuid);
CREATE INDEX catalog_tracks_track ON catalog_tracks(track_uuid);
CREATE UNIQUE INDEX catalog_tracks_catalog_uuid_unique ON catalog_tracks(catalog_uuid, uuid);
CREATE INDEX catalog_tracks_file_path ON catalog_tracks(catalog_uuid, file_path) WHERE file_path IS NOT NULL;
CREATE INDEX catalog_tracks_file_uri ON catalog_tracks(catalog_uuid, provider, file_uri) WHERE file_uri IS NOT NULL;
CREATE INDEX catalog_tracks_audio_fingerprint ON catalog_tracks(audio_fingerprint) WHERE audio_fingerprint IS NOT NULL AND audio_fingerprint <> '';
CREATE INDEX catalog_tracks_audio_sha256 ON catalog_tracks(audio_sha256) WHERE audio_sha256 IS NOT NULL AND audio_sha256 <> '';
CREATE INDEX catalog_tracks_file_sha256 ON catalog_tracks(file_sha256) WHERE file_sha256 IS NOT NULL AND file_sha256 <> '';
CREATE INDEX catalog_tracks_isrc ON catalog_tracks(isrc) WHERE isrc IS NOT NULL AND isrc <> '';

CREATE TABLE catalog_playlists ( -- Playlists and folders of a source.
  catalog_uuid TEXT NOT NULL REFERENCES catalogs(uuid) ON DELETE CASCADE, -- Catalog that owns this playlist node.
  file_modified_at DATETIME, -- Modification time of the playlist's file when its entries were last read or written.
  file_path TEXT, -- The .m3u or .m3u8 file the playlist came from, relative to the catalog's source; NULL when it didn't come from a file.
  kind TEXT NOT NULL CHECK (kind IN ('folder', 'playlist')), -- Node type, either folder or playlist.
  name TEXT NOT NULL, -- Playlist or folder name.
  parent_uuid TEXT, -- Parent folder in the same catalog, when nested.
  position INTEGER NOT NULL DEFAULT 0, -- Sort position within the parent folder.
  uuid TEXT NOT NULL PRIMARY KEY, -- Stable playlist or folder identifier.
  FOREIGN KEY (catalog_uuid, parent_uuid) REFERENCES catalog_playlists(catalog_uuid, uuid) ON DELETE CASCADE
);
CREATE UNIQUE INDEX catalog_playlists_catalog_uuid_unique ON catalog_playlists(catalog_uuid, uuid);
CREATE INDEX catalog_playlists_tree ON catalog_playlists(catalog_uuid, parent_uuid, position);

CREATE TABLE catalog_playlist_tracks ( -- Ordered entries of a playlist. A track can appear more than once.
  catalog_track_uuid TEXT NOT NULL, -- Observed catalog track included in the playlist.
  catalog_uuid TEXT NOT NULL, -- Catalog that owns both the playlist and observed track.
  playlist_uuid TEXT NOT NULL, -- Playlist that contains this entry.
  position INTEGER NOT NULL, -- Sort position inside the playlist.
  PRIMARY KEY (playlist_uuid, position),
  FOREIGN KEY (catalog_uuid, playlist_uuid) REFERENCES catalog_playlists(catalog_uuid, uuid) ON DELETE CASCADE,
  FOREIGN KEY (catalog_uuid, catalog_track_uuid) REFERENCES catalog_tracks(catalog_uuid, uuid) ON DELETE RESTRICT
);
CREATE INDEX catalog_playlist_tracks_catalog_track ON catalog_playlist_tracks(catalog_track_uuid);

CREATE TABLE activities ( -- History of the operations tools ran on the library, such as an import or an analysis.
  applied_at DATETIME, -- When the operation was applied.
  artifact_uri TEXT, -- File or folder the operation wrote outside the library, when there is one.
  created_at DATETIME NOT NULL, -- When the operation was planned.
  dest_json TEXT NOT NULL CHECK (json_valid(dest_json)), -- What the operation changed, as a JSON object with kind, uri and uuid.
  error TEXT, -- Why the operation failed.
  operation TEXT NOT NULL, -- Type of operation, such as add, update or join.
  options_json TEXT CHECK (options_json IS NULL OR json_valid(options_json)), -- Options the operation ran with, as a JSON object, such as {"action":"analyze"}.
  src_json TEXT NOT NULL CHECK (json_valid(src_json) AND json_type(src_json) = 'array'), -- What the operation read from, as a JSON array of objects like dest_json.
  status TEXT NOT NULL CHECK (status IN ('planned', 'running', 'applied', 'undone', 'failed')), -- State of the operation: planned, running, applied, undone or failed.
  summary_json TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(summary_json)), -- Counts of the rows changed, as a JSON object.
  undone_at DATETIME, -- When the operation was undone.
  uuid TEXT NOT NULL PRIMARY KEY -- Activity identifier.
);

CREATE TABLE activity_changes ( -- Rows an activity changed, in order.
  action TEXT NOT NULL, -- What happened to the row, such as insert, update or delete.
  activity_uuid TEXT NOT NULL REFERENCES activities(uuid) ON DELETE CASCADE, -- Activity that made the change.
  after_json TEXT CHECK (after_json IS NULL OR json_valid(after_json)), -- The row after an update, as a JSON object; null for an insert.
  before_json TEXT CHECK (before_json IS NULL OR json_valid(before_json)), -- Values an update or delete replaced, as a JSON object.
  change_index INTEGER NOT NULL, -- Order of the change within the activity, from 0.
  key_json TEXT CHECK (key_json IS NULL OR json_valid(key_json)), -- Primary key of the row, as a JSON object of column names and values.
  table_name TEXT, -- Table of the row.
  PRIMARY KEY (activity_uuid, change_index)
);
CREATE INDEX activity_changes_table_key ON activity_changes(table_name, key_json);

-- +goose Down
DROP TABLE IF EXISTS activity_changes;
DROP TABLE IF EXISTS activities;
DROP TABLE IF EXISTS catalog_playlist_tracks;
DROP TABLE IF EXISTS catalog_playlists;
DROP TABLE IF EXISTS catalog_tracks;
DROP TABLE IF EXISTS waveforms;
DROP TABLE IF EXISTS vbr_info;
DROP TABLE IF EXISTS phrases;
DROP TABLE IF EXISTS cues;
DROP TABLE IF EXISTS beats;
DROP TABLE IF EXISTS analysis_files;
DROP TABLE IF EXISTS analyses;
DROP TABLE IF EXISTS artwork_files;
DROP TABLE IF EXISTS tracks;
DROP TABLE IF EXISTS albums;
DROP TABLE IF EXISTS artists;
DROP TABLE IF EXISTS catalog_files;
DROP TABLE IF EXISTS catalogs;
PRAGMA user_version = 0;
