CREATE UNIQUE INDEX analyses_selected ON analyses(track_uuid) WHERE selected = 1;
CREATE INDEX analyses_track ON analyses(track_uuid, engine);
CREATE INDEX assets_analysis ON assets(analysis_uuid) WHERE analysis_uuid IS NOT NULL;
CREATE UNIQUE INDEX assets_path ON assets(coalesce(track_uuid, ''), path);
CREATE INDEX cues_track ON cues(track_uuid);
CREATE INDEX playlist_items_cue ON playlist_items(cue_uuid) WHERE cue_uuid IS NOT NULL;
CREATE INDEX playlist_items_track ON playlist_items(track_uuid) WHERE track_uuid IS NOT NULL;
CREATE INDEX playlists_tree ON playlists(kind, parent_uuid, position);
CREATE INDEX tracks_file_path ON tracks(file_path);
CREATE TABLE analyses (
  created_at DATETIME,
  engine TEXT NOT NULL,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  "key" TEXT CHECK ("key" IS NULL OR "key" IN ('1A', '2A', '3A', '4A', '5A', '6A', '7A', '8A', '9A', '10A', '11A', '12A', '1B', '2B', '3B', '4B', '5B', '6B', '7B', '8B', '9B', '10B', '11B', '12B')),
  lufs REAL,
  peak REAL,
  selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1)),
  tempo INTEGER,
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE,
  uuid TEXT NOT NULL PRIMARY KEY,
  version TEXT
);
CREATE TABLE assets (
  analysis_uuid TEXT REFERENCES analyses(uuid) ON DELETE CASCADE,
  data BLOB,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  kind TEXT NOT NULL,
  mime TEXT,
  path TEXT NOT NULL,
  sha256 TEXT,
  size INTEGER,
  track_uuid TEXT REFERENCES tracks(uuid) ON DELETE CASCADE,
  uuid TEXT NOT NULL PRIMARY KEY
);
CREATE TABLE cues (
  active_loop INTEGER,
  analysis_uuid TEXT REFERENCES analyses(uuid) ON DELETE CASCADE,
  color INTEGER,
  comment TEXT,
  end_us INTEGER,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  kind TEXT NOT NULL CHECK (kind IN ('memory', 'hot_a', 'hot_b', 'hot_c', 'hot_d', 'hot_e', 'hot_f', 'hot_g', 'hot_h')),
  loop_denominator INTEGER,
  loop_numerator INTEGER,
  start_us INTEGER,
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE,
  uuid TEXT NOT NULL PRIMARY KEY
);
CREATE TABLE meta (
  "key" TEXT NOT NULL PRIMARY KEY,
  value TEXT NOT NULL CHECK (json_valid(value))
);
CREATE TABLE playlist_items (
  cue_uuid TEXT REFERENCES cues(uuid) ON DELETE CASCADE,
  playlist_uuid TEXT NOT NULL REFERENCES playlists(uuid) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  track_uuid TEXT REFERENCES tracks(uuid) ON DELETE CASCADE,
  PRIMARY KEY (playlist_uuid, position),
  CHECK ((track_uuid IS NULL) <> (cue_uuid IS NULL))
);
CREATE TABLE playlists (
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  folder INTEGER NOT NULL DEFAULT 0 CHECK (folder IN (0, 1)),
  kind TEXT NOT NULL CHECK (kind IN ('playlist', 'history', 'tag', 'hotcues')),
  name TEXT,
  parent_uuid TEXT REFERENCES playlists(uuid) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  uuid TEXT NOT NULL PRIMARY KEY
);
CREATE TABLE tracks (
  added_at DATETIME,
  album TEXT,
  album_artist TEXT,
  artist TEXT,
  bitrate INTEGER,
  color TEXT,
  comment TEXT,
  composer TEXT,
  created_at DATETIME,
  disc_number INTEGER,
  duration INTEGER,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  file_path TEXT,
  file_size INTEGER,
  genre TEXT,
  isrc TEXT,
  "key" TEXT CHECK ("key" IS NULL OR "key" IN ('1A', '2A', '3A', '4A', '5A', '6A', '7A', '8A', '9A', '10A', '11A', '12A', '1B', '2B', '3B', '4B', '5B', '6B', '7B', '8B', '9B', '10B', '11B', '12B')),
  label TEXT,
  lyricist TEXT,
  mix_name TEXT,
  original_artist TEXT,
  play_count INTEGER,
  rating INTEGER,
  release_date TEXT,
  remixer TEXT,
  sample_depth INTEGER,
  sample_rate INTEGER,
  tempo INTEGER,
  title TEXT,
  track_number INTEGER,
  uuid TEXT NOT NULL PRIMARY KEY,
  year INTEGER
);
