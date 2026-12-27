-- +goose Up
ALTER TABLE waveforms ADD COLUMN data_packed BLOB; -- The entries of data, packed; data is null when this is set. See Waveforms.

CREATE TABLE meta ( -- Facts about the file itself, in one row.
  id INTEGER PRIMARY KEY CHECK (id = 1), -- Always 1, which keeps the table to one row.
  min_reader_level INTEGER NOT NULL DEFAULT 0 -- Lowest migration level that reads the file correctly; code that knows fewer migrations refuses it.
);
INSERT INTO meta (id, min_reader_level) VALUES (1, 4);
