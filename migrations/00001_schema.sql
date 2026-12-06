-- +goose Up
-- CDB v1. Every table is keyed by a random UUIDv7 (or by its parent's UUID),
-- and rows keep insertion order: readers order by rowid where order matters. A
-- library and a single-track sidecar (<audio>.cdb) use this same schema.
--
-- A track is one recording. Each source (a USB export, a rekordbox or Serato
-- library, a folder) is a catalog, and each row a source has is one
-- catalog_tracks row pointing at a track: exact duplicates are several
-- catalog_tracks rows pointing at one track. Near duplicates and replacements
-- are separate tracks joined by track_links.
--
-- ext is a JSON object keyed by namespace ("onelibrary", "bea7", ...) for data
-- with no column here. Importers store on the catalog's rows exactly the source
-- values their exporter can't derive, so a catalog round-trips row for row.

-- Library-level JSON values.
CREATE TABLE meta (
  "key" TEXT NOT NULL PRIMARY KEY,
  value TEXT NOT NULL CHECK (json_valid(value))
);

-- Optional artist and album identities. A track's own name columns are what it
-- displays; links to these rows add identity and richer metadata in ext.
CREATE TABLE artists (
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  name TEXT NOT NULL,
  uuid TEXT NOT NULL PRIMARY KEY
);

CREATE TABLE albums (
  artist_uuid TEXT REFERENCES artists(uuid) ON DELETE SET NULL,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  name TEXT NOT NULL,
  uuid TEXT NOT NULL PRIMARY KEY
);

-- tempo is BPM x 100; duration is in seconds; key is Camelot.
CREATE TABLE tracks (
  added_at DATETIME,
  album TEXT,
  album_artist TEXT,
  album_uuid TEXT REFERENCES albums(uuid) ON DELETE SET NULL,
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

-- role is artist, remixer, original_artist, composer, lyricist or any other
-- credit; position orders several artists in one role.
CREATE TABLE track_artists (
  artist_uuid TEXT NOT NULL REFERENCES artists(uuid) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  role TEXT NOT NULL,
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE,
  PRIMARY KEY (track_uuid, role, position)
);

-- version: the two tracks are near duplicates (an edit, a remaster).
-- replaces: track_uuid supersedes other_uuid; playlists and exports follow the
-- link to the newest track, and the replaced track keeps its sources.
CREATE TABLE track_links (
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  kind TEXT NOT NULL CHECK (kind IN ('version', 'replaces')),
  other_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE,
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid) ON DELETE CASCADE,
  PRIMARY KEY (track_uuid, other_uuid, kind),
  CHECK (track_uuid <> other_uuid)
);

-- kind names the source format (onelibrary, rekordbox, serato, folder). ext
-- holds source-level data such as a OneLibrary export's settings tables.
CREATE TABLE catalogs (
  created_at DATETIME,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  kind TEXT NOT NULL,
  name TEXT,
  uri TEXT,
  uuid TEXT NOT NULL PRIMARY KEY
);

-- One row per row a source has, keyed by the source's own id. path, file_size
-- and file_sha256 identify the file it saw; ext holds what the source says that
-- the track doesn't. Merging duplicates repoints track_uuid.
CREATE TABLE catalog_tracks (
  catalog_uuid TEXT NOT NULL REFERENCES catalogs(uuid) ON DELETE CASCADE,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  file_sha256 TEXT,
  file_size INTEGER,
  path TEXT,
  seen_at DATETIME,
  source_id TEXT NOT NULL,
  track_uuid TEXT NOT NULL REFERENCES tracks(uuid),
  uuid TEXT NOT NULL PRIMARY KEY,
  UNIQUE (catalog_uuid, source_id)
);

-- One run of an analysis engine (rekordbox, bea7, ...) over a track. A track
-- can have any number; at most one is selected. tempo is BPM x 100; key is
-- Camelot.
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

-- Hot cues, memory cues and loops. analysis_uuid is set for cues an engine
-- generated. kind is memory or a hot cue slot, hot_a to hot_h. Positions are
-- in microseconds; end_us is set for loops.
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

-- Files that belong to a track (or to the library when track_uuid is NULL):
-- artwork, analysis output such as beat grids and ANLZ files, shaders,
-- visualizer data. path is the asset's place relative to the library root and
-- names it within its track. data is NULL when the file lives only at path.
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

-- Ordered trees of tracks or cues: playlists, play history, tags (a folder is
-- a tag category) and hot cue banks. catalog_uuid is NULL for the library's
-- own playlists.
CREATE TABLE playlists (
  catalog_uuid TEXT REFERENCES catalogs(uuid) ON DELETE CASCADE,
  ext TEXT CHECK (ext IS NULL OR (json_valid(ext) AND json_type(ext) = 'object')),
  folder INTEGER NOT NULL DEFAULT 0 CHECK (folder IN (0, 1)),
  kind TEXT NOT NULL CHECK (kind IN ('playlist', 'history', 'tag', 'hotcues')),
  name TEXT,
  parent_uuid TEXT REFERENCES playlists(uuid) ON DELETE CASCADE,
  position INTEGER NOT NULL DEFAULT 0,
  uuid TEXT NOT NULL PRIMARY KEY
);

CREATE TABLE playlist_items (
  cue_uuid TEXT REFERENCES cues(uuid) ON DELETE CASCADE,
  playlist_uuid TEXT NOT NULL REFERENCES playlists(uuid) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  track_uuid TEXT REFERENCES tracks(uuid) ON DELETE CASCADE,
  PRIMARY KEY (playlist_uuid, position),
  CHECK ((track_uuid IS NULL) <> (cue_uuid IS NULL))
);

CREATE UNIQUE INDEX analyses_selected ON analyses(track_uuid) WHERE selected = 1;
CREATE INDEX analyses_track ON analyses(track_uuid, engine);
CREATE UNIQUE INDEX assets_path ON assets(coalesce(track_uuid, ''), path);
CREATE INDEX assets_analysis ON assets(analysis_uuid) WHERE analysis_uuid IS NOT NULL;
CREATE INDEX cues_track ON cues(track_uuid);
CREATE INDEX albums_artist ON albums(artist_uuid);
CREATE INDEX artists_name ON artists(name);
CREATE INDEX catalog_tracks_track ON catalog_tracks(track_uuid);
CREATE INDEX catalog_tracks_file ON catalog_tracks(file_sha256) WHERE file_sha256 IS NOT NULL;
CREATE INDEX playlists_tree ON playlists(catalog_uuid, kind, parent_uuid, position);
CREATE INDEX track_artists_artist ON track_artists(artist_uuid);
CREATE INDEX track_links_other ON track_links(other_uuid);
CREATE INDEX tracks_album ON tracks(album_uuid);
CREATE INDEX playlist_items_track ON playlist_items(track_uuid) WHERE track_uuid IS NOT NULL;
CREATE INDEX playlist_items_cue ON playlist_items(cue_uuid) WHERE cue_uuid IS NOT NULL;
CREATE INDEX tracks_file_path ON tracks(file_path);

-- +goose Down
DROP TABLE playlist_items;
DROP TABLE playlists;
DROP TABLE assets;
DROP TABLE cues;
DROP TABLE analyses;
DROP TABLE catalog_tracks;
DROP TABLE catalogs;
DROP TABLE track_links;
DROP TABLE track_artists;
DROP TABLE tracks;
DROP TABLE albums;
DROP TABLE artists;
DROP TABLE meta;
