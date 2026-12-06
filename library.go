package cdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"

	"github.com/cockroachdb/errors"
	"github.com/google/uuid"
)

const (
	AssetANLZ       = "anlz"
	AssetArtwork    = "artwork"
	AssetBeats      = "beats"
	AssetPhrase     = "phrase"
	AssetShader     = "shader"
	AssetThumbnail  = "artwork.thumb"
	AssetVisualizer = "visualizer"
	AssetWaveform   = "waveform"
)

const (
	PlaylistHistory  = "history"
	PlaylistHotCues  = "hotcues"
	PlaylistPlaylist = "playlist"
	PlaylistTag      = "tag"
)

var Namespace = uuid.MustParse("c0deba5e-cdb0-4c0d-8000-000000000001")

type Library struct {
	Analyses      []Analysis
	Assets        []Asset
	Cues          []Cue
	Meta          []Meta
	PlaylistItems []PlaylistItem
	Playlists     []Playlist
	Tracks        []Track
}

func ID(parts ...string) string {
	name := ""
	for i, p := range parts {
		if i > 0 {
			name += "\x00"
		}
		name += p
	}
	return uuid.NewSHA1(Namespace, []byte(name)).String()
}

func NewAsset(trackUUID *string, kind, path string, data []byte) Asset {
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	size := int64(len(data))
	owner := ""
	if trackUUID != nil {
		owner = *trackUUID
	}
	return Asset{Data: data, Kind: kind, Path: path, Sha256: &sha, Size: &size, TrackUuid: trackUUID, Uuid: ID("asset", owner, path)}
}

func Load(ctx context.Context, db DBTX) (Library, error) {
	q := New(db)
	var lib Library
	var err error
	if lib.Meta, err = q.ListMeta(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load meta")
	}
	if lib.Tracks, err = q.ListTracks(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load tracks")
	}
	if lib.Analyses, err = q.ListAnalyses(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load analyses")
	}
	if lib.Cues, err = q.ListCues(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load cues")
	}
	if lib.Assets, err = q.ListAssets(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load assets")
	}
	if lib.Playlists, err = q.ListPlaylists(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load playlists")
	}
	if lib.PlaylistItems, err = q.ListPlaylistItems(ctx); err != nil {
		return lib, errors.Wrap(err, "cdb: load playlist items")
	}
	return lib, nil
}

func Save(ctx context.Context, db DBTX, lib Library) error {
	q := New(db)
	for _, m := range lib.Meta {
		if err := q.PutMeta(ctx, PutMetaParams(m)); err != nil {
			return errors.Wrapf(err, "cdb: save meta %s", m.Key)
		}
	}
	for _, t := range lib.Tracks {
		if err := q.InsertTrack(ctx, InsertTrackParams(t)); err != nil {
			return errors.Wrapf(err, "cdb: save track %s", t.Uuid)
		}
	}
	for _, a := range lib.Analyses {
		if err := q.InsertAnalysis(ctx, InsertAnalysisParams(a)); err != nil {
			return errors.Wrapf(err, "cdb: save analysis %s", a.Uuid)
		}
	}
	for _, c := range lib.Cues {
		if err := q.InsertCue(ctx, InsertCueParams(c)); err != nil {
			return errors.Wrapf(err, "cdb: save cue %s", c.Uuid)
		}
	}
	for _, a := range lib.Assets {
		if err := q.InsertAsset(ctx, InsertAssetParams(a)); err != nil {
			return errors.Wrapf(err, "cdb: save asset %s", a.Path)
		}
	}
	for _, p := range lib.Playlists {
		if err := q.InsertPlaylist(ctx, InsertPlaylistParams(p)); err != nil {
			return errors.Wrapf(err, "cdb: save playlist %s", p.Uuid)
		}
	}
	for _, i := range lib.PlaylistItems {
		if err := q.InsertPlaylistItem(ctx, InsertPlaylistItemParams(i)); err != nil {
			return errors.Wrapf(err, "cdb: save playlist item %s/%d", i.PlaylistUuid, i.Position)
		}
	}
	return nil
}

func (lib Library) Track(trackUUID string) Library {
	var out Library
	for _, t := range lib.Tracks {
		if t.Uuid == trackUUID {
			out.Tracks = append(out.Tracks, t)
		}
	}
	analyses := map[string]bool{}
	for _, a := range lib.Analyses {
		if a.TrackUuid == trackUUID {
			out.Analyses = append(out.Analyses, a)
			analyses[a.Uuid] = true
		}
	}
	for _, c := range lib.Cues {
		if c.TrackUuid == trackUUID {
			out.Cues = append(out.Cues, c)
		}
	}
	out.Assets = slices.DeleteFunc(slices.Clone(lib.Assets), func(a Asset) bool {
		return a.TrackUuid == nil || *a.TrackUuid != trackUUID
	})
	return out
}
