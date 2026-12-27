CREATE TABLE schema_versions ( -- Minor versions applied to the file. A file without this table is version 2.0.
  applied_at DATETIME NOT NULL, -- When the migration was applied.
  minor INTEGER NOT NULL PRIMARY KEY -- Minor version, the number of the migration file.
);
INSERT INTO schema_versions (applied_at, minor) VALUES (strftime('%Y-%m-%dT%H:%M:%fZ'), 1);

CREATE INDEX IF NOT EXISTS waveforms_kind ON waveforms(kind, analysis_uuid, waveform_id);
