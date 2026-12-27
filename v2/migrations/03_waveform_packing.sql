-- Runs only on version 2.2: a skipped migration would otherwise go unnoticed, since the version is the highest minor recorded.
SELECT 1 WHERE (SELECT max(minor) FROM schema_versions) IS NOT 2 AND json_extract('{}', 'migration 03 needs version 2.2');
ALTER TABLE waveforms ADD COLUMN data_packed BLOB; -- The entries of data, packed, for a row whose data is null. See Waveforms.
INSERT INTO schema_versions (applied_at, minor) VALUES (strftime('%Y-%m-%dT%H:%M:%fZ'), 3);
