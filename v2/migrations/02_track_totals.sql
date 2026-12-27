-- Runs only on version 2.1: a skipped migration would otherwise go unnoticed, since the version is the highest minor recorded.
SELECT 1 WHERE (SELECT max(minor) FROM schema_versions) IS NOT 1 AND json_extract('{}', 'migration 02 needs version 2.1');
ALTER TABLE tracks ADD COLUMN track_count INTEGER CHECK (track_count IS NULL OR track_count > 0); -- Number of tracks on the disc or release.
ALTER TABLE tracks ADD COLUMN disc_count INTEGER CHECK (disc_count IS NULL OR disc_count > 0); -- Number of discs in the release.
ALTER TABLE catalog_tracks ADD COLUMN track_count INTEGER CHECK (track_count IS NULL OR track_count > 0); -- Source-observed number of tracks on the disc or release.
ALTER TABLE catalog_tracks ADD COLUMN disc_count INTEGER CHECK (disc_count IS NULL OR disc_count > 0); -- Source-observed number of discs in the release.
INSERT INTO schema_versions (applied_at, minor) VALUES (strftime('%Y-%m-%dT%H:%M:%fZ'), 2);
