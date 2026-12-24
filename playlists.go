package cdb

import (
	"context"
	"database/sql"
	"slices"

	"github.com/cockroachdb/errors"
)

// ! MovePlaylistTrack moves the entry at position from to position to, and shifts the entries between them.
func MovePlaylistTrack(ctx context.Context, db *sql.DB, playlist string, from, to int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := New(tx)
	entries, err := q.ListPlaylistTracks(ctx, playlist)
	if err != nil {
		return err
	}
	at := func(position int64) int {
		return slices.IndexFunc(entries, func(e CatalogPlaylistTrack) bool { return e.Position == position })
	}
	i, j := at(from), at(to)
	if i < 0 || j < 0 {
		return errors.Newf("cdb: playlist %s has no entries at positions %d and %d", playlist, from, to)
	}
	moved := slices.Insert(slices.Delete(slices.Clone(entries), i, i+1), j, entries[i])
	for k, e := range entries {
		if moved[k].CatalogTrackUuid == e.CatalogTrackUuid {
			continue
		}
		if err := q.SetPlaylistTrack(ctx, SetPlaylistTrackParams{CatalogTrackUuid: moved[k].CatalogTrackUuid, PlaylistUuid: playlist, Position: e.Position}); err != nil {
			return err
		}
	}
	return tx.Commit()
}
