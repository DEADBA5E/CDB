package cdb

import (
	"context"
	"database/sql"
	"slices"

	"github.com/cockroachdb/errors"
)

var ErrPlaylistChanged = errors.New("cdb: the playlist changed since it was read")

// ! SetPlaylistTracks replaces a playlist's entries with the catalog tracks in after, at positions from 1.
// ! It returns ErrPlaylistChanged and saves nothing unless the entries are still the ones in before.
func SetPlaylistTracks(ctx context.Context, db *sql.DB, playlist string, before, after []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := CheckWritable(ctx, tx); err != nil {
		return err
	}
	q := New(tx)
	node, err := q.GetCatalogPlaylist(ctx, playlist)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.Wrapf(ErrPlaylistChanged, "playlist %s is gone", playlist)
	}
	if err != nil {
		return err
	}
	entries, err := q.ListPlaylistTracks(ctx, playlist)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(entries, before, func(e CatalogPlaylistTrack, track string) bool { return e.CatalogTrackUuid == track }) {
		return ErrPlaylistChanged
	}
	if err := q.DeletePlaylistTracks(ctx, playlist); err != nil {
		return err
	}
	for i, track := range after {
		if err := q.InsertCatalogPlaylistTrack(ctx, InsertCatalogPlaylistTrackParams{CatalogTrackUuid: track, CatalogUuid: node.CatalogUuid, PlaylistUuid: playlist, Position: int64(i + 1)}); err != nil {
			return err
		}
	}
	if err := validatePlaylistTree(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ! MovePlaylistTrack moves the entry at position from to position to, and shifts the entries between them.
func MovePlaylistTrack(ctx context.Context, db *sql.DB, playlist string, from, to int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := CheckWritable(ctx, tx); err != nil {
		return err
	}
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
