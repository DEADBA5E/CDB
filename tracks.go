package cdb

import (
	"context"
	"database/sql"
	"slices"

	"github.com/cockroachdb/errors"
)

func Merge(ctx context.Context, db *sql.DB, from, into string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "cdb: merge")
	}
	defer tx.Rollback()
	if err := MergeTx(ctx, tx, from, into); err != nil {
		return err
	}
	return errors.Wrap(tx.Commit(), "cdb: merge")
}

func MergeTx(ctx context.Context, tx *sql.Tx, from, into string) error {
	if from == into {
		return errors.Newf("cdb: merge %s into itself", from)
	}
	q := New(tx)
	if _, err := q.GetTrack(ctx, into); err != nil {
		return errors.Wrapf(err, "cdb: merge into %s", into)
	}
	steps := []func(context.Context, string, string) error{
		func(ctx context.Context, f, i string) error {
			return q.MergeCatalogTracks(ctx, MergeCatalogTracksParams{From: f, Into: i})
		},
		func(ctx context.Context, f, i string) error {
			return q.MergePlaylistItems(ctx, MergePlaylistItemsParams{From: &f, Into: &i})
		},
		func(ctx context.Context, f, i string) error {
			return moveAnalyses(ctx, q, f, i)
		},
		func(ctx context.Context, f, i string) error {
			return moveCues(ctx, q, f, i)
		},
		func(ctx context.Context, f, i string) error {
			return q.MergeAssets(ctx, MergeAssetsParams{From: &f, Into: &i})
		},
		func(ctx context.Context, f, i string) error {
			return q.MergeTrackLinks(ctx, MergeTrackLinksParams{From: f, Into: i})
		},
		func(ctx context.Context, f, i string) error {
			return q.MergeTrackLinksOther(ctx, MergeTrackLinksOtherParams{From: f, Into: i})
		},
	}
	for _, step := range steps {
		if err := step(ctx, from, into); err != nil {
			return errors.Wrapf(err, "cdb: merge %s into %s", from, into)
		}
	}
	n, err := q.DeleteTrack(ctx, from)
	if err != nil {
		return errors.Wrapf(err, "cdb: merge %s into %s", from, into)
	}
	if n == 0 {
		return errors.Newf("cdb: merge: no track %s", from)
	}
	links, err := q.ListTrackLinks(ctx)
	if err != nil {
		return errors.Wrap(err, "cdb: merge")
	}
	for _, l := range links {
		if l.Kind == LinkReplaces && l.OtherUuid == into && replacedBy(links, l.TrackUuid, into) {
			return errors.Newf("cdb: merge %s into %s would make %s replace itself", from, into, into)
		}
	}
	return nil
}

func Link(ctx context.Context, db DBTX, kind, trackUUID, otherUUID string) error {
	if kind == LinkReplaces {
		links, err := New(db).ListTrackLinks(ctx)
		if err != nil {
			return errors.Wrap(err, "cdb: link")
		}
		if replacedBy(links, trackUUID, otherUUID) {
			return errors.Newf("cdb: link: %s already replaces %s", otherUUID, trackUUID)
		}
	}
	err := New(db).InsertTrackLink(ctx, InsertTrackLinkParams{Kind: kind, OtherUuid: otherUUID, TrackUuid: trackUUID})
	return errors.Wrapf(err, "cdb: link %s %s %s", trackUUID, kind, otherUUID)
}

func Unlink(ctx context.Context, db DBTX, kind, trackUUID, otherUUID string) error {
	err := New(db).DeleteTrackLink(ctx, DeleteTrackLinkParams{Kind: kind, OtherUuid: otherUUID, TrackUuid: trackUUID})
	return errors.Wrapf(err, "cdb: unlink %s %s %s", trackUUID, kind, otherUUID)
}

func replacedBy(links []TrackLink, trackUUID, otherUUID string) bool {
	seen := map[string]bool{}
	queue := []string{trackUUID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == otherUUID {
			return true
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		for _, l := range links {
			if l.Kind == LinkReplaces && l.OtherUuid == cur {
				queue = append(queue, l.TrackUuid)
			}
		}
	}
	return false
}

func moveAnalyses(ctx context.Context, q *Queries, from, into string) error {
	if err := dropShadowedAnalyses(ctx, q, from, into); err != nil {
		return err
	}
	kept, err := q.ListTrackAnalyses(ctx, into)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(kept, func(a Analysis) bool { return a.Selected == 1 }) {
		if err := q.UnselectAnalyses(ctx, from); err != nil {
			return err
		}
	}
	return q.MergeAnalyses(ctx, MergeAnalysesParams{From: from, Into: into})
}

func dropShadowedAnalyses(ctx context.Context, q *Queries, from, into string) error {
	kept, err := q.ListTrackAssetPaths(ctx, &into)
	if err != nil {
		return err
	}
	owners := map[string]string{}
	for _, a := range kept {
		if a.AnalysisUuid != nil {
			owners[a.Path] = *a.AnalysisUuid
		}
	}
	assets, err := q.ListTrackAssetPaths(ctx, &from)
	if err != nil {
		return err
	}
	shadowed := map[string]string{}
	for _, a := range assets {
		if owner, ok := owners[a.Path]; ok && a.AnalysisUuid != nil {
			shadowed[*a.AnalysisUuid] = owner
		}
	}
	if len(shadowed) == 0 {
		return nil
	}
	keptAnalyses, err := q.ListTrackAnalyses(ctx, into)
	if err != nil {
		return err
	}
	analyses, err := q.ListTrackAnalyses(ctx, from)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(keptAnalyses, func(a Analysis) bool { return a.Selected == 1 }) {
		for _, a := range analyses {
			if owner, ok := shadowed[a.Uuid]; ok && a.Selected == 1 {
				if err := q.SelectAnalysis(ctx, SelectAnalysisParams{TrackUuid: into, Uuid: owner}); err != nil {
					return err
				}
			}
		}
	}
	for analysis, owner := range shadowed {
		if err := q.MergeCueAnalysis(ctx, MergeCueAnalysisParams{From: &analysis, Into: &owner}); err != nil {
			return err
		}
		if err := q.DeleteAnalysis(ctx, analysis); err != nil {
			return err
		}
	}
	return nil
}

func moveCues(ctx context.Context, q *Queries, from, into string) error {
	kept, err := q.ListTrackCues(ctx, into)
	if err != nil {
		return err
	}
	cues, err := q.ListTrackCues(ctx, from)
	if err != nil {
		return err
	}
	for _, c := range cues {
		i := slices.IndexFunc(kept, func(k Cue) bool { return sameSlot(k, c) })
		if i < 0 {
			continue
		}
		if err := q.MergeCueItems(ctx, MergeCueItemsParams{From: &c.Uuid, Into: &kept[i].Uuid}); err != nil {
			return err
		}
		if err := q.DeleteCue(ctx, c.Uuid); err != nil {
			return err
		}
	}
	return q.MergeCues(ctx, MergeCuesParams{From: from, Into: into})
}

func sameSlot(a, b Cue) bool {
	return a.Kind == b.Kind && (a.Kind != CueMemory || equalPtr(a.StartUs, b.StartUs) && equalPtr(a.EndUs, b.EndUs))
}

func equalPtr[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
