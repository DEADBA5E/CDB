-- +goose Up
CREATE INDEX IF NOT EXISTS waveforms_kind ON waveforms(kind, analysis_uuid, waveform_id);
ALTER TABLE tracks ADD COLUMN track_count INTEGER CHECK (track_count IS NULL OR track_count > 0); -- Number of tracks on the disc or release.
ALTER TABLE tracks ADD COLUMN disc_count INTEGER CHECK (disc_count IS NULL OR disc_count > 0); -- Number of discs in the release.
ALTER TABLE catalog_tracks ADD COLUMN track_count INTEGER CHECK (track_count IS NULL OR track_count > 0); -- Source-observed number of tracks on the disc or release.
ALTER TABLE catalog_tracks ADD COLUMN disc_count INTEGER CHECK (disc_count IS NULL OR disc_count > 0); -- Source-observed number of discs in the release.
