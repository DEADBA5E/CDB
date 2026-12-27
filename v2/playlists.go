package v2

import (
	"context"
	"database/sql"
	"maps"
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
	if err := ReplacePlaylistTracks(ctx, tx, node.CatalogUuid, playlist, after); err != nil {
		return err
	}
	if err := validatePlaylistTree(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ! ReplacePlaylistTracks is SetPlaylistTracks inside a transaction, without its checks. An entry whose
// ! track stays is moved, not made again, so it keeps the columns that a newer minor version adds.
func ReplacePlaylistTracks(ctx context.Context, tx *sql.Tx, catalog, playlist string, after []string) error {
	q := New(tx)
	entries, err := q.ListPlaylistTracks(ctx, playlist)
	if err != nil {
		return err
	}
	left := map[string][]int64{}
	for _, e := range entries {
		left[e.CatalogTrackUuid] = append(left[e.CatalogTrackUuid], e.Position)
	}
	moves := map[int64]int64{}
	var added []InsertCatalogPlaylistTrackParams
	for i, track := range after {
		to := int64(i + 1)
		if from := left[track]; len(from) > 0 {
			moves[from[0]], left[track] = to, from[1:]
			continue
		}
		added = append(added, InsertCatalogPlaylistTrackParams{CatalogTrackUuid: track, CatalogUuid: catalog, PlaylistUuid: playlist, Position: to})
	}
	for _, positions := range left {
		for _, position := range positions {
			if err := q.DeletePlaylistTrack(ctx, DeletePlaylistTrackParams{PlaylistUuid: playlist, Position: position}); err != nil {
				return err
			}
		}
	}
	if err := movePlaylistTracks(ctx, q, playlist, moves); err != nil {
		return err
	}
	for _, entry := range added {
		if err := q.InsertCatalogPlaylistTrack(ctx, entry); err != nil {
			return err
		}
	}
	return nil
}

// ! movePlaylistTracks moves entries from the positions that are the keys of moves to its values, by way
// ! of positions that nothing uses, since two entries can't share one.
func movePlaylistTracks(ctx context.Context, q *Queries, playlist string, moves map[int64]int64) error {
	maps.DeleteFunc(moves, func(from, to int64) bool { return from == to })
	if len(moves) == 0 {
		return nil
	}
	entries, err := q.ListPlaylistTracks(ctx, playlist)
	if err != nil {
		return err
	}
	free := entries[len(entries)-1].Position
	for _, to := range moves {
		free = max(free, to)
	}
	parked := map[int64]int64{}
	for from, to := range moves {
		free++
		parked[free] = to
		if err := q.SetPlaylistTrackPosition(ctx, SetPlaylistTrackPositionParams{FromPosition: from, PlaylistUuid: playlist, ToPosition: free}); err != nil {
			return err
		}
	}
	for from, to := range parked {
		if err := q.SetPlaylistTrackPosition(ctx, SetPlaylistTrackPositionParams{FromPosition: from, PlaylistUuid: playlist, ToPosition: to}); err != nil {
			return err
		}
	}
	return nil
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
	moves := map[int64]int64{}
	for k, e := range entries {
		moves[moved[k].Position] = e.Position
	}
	if err := movePlaylistTracks(ctx, q, playlist, moves); err != nil {
		return err
	}
	return tx.Commit()
}
