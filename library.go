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
	CatalogOneLibrary = "onelibrary"
	LinkReplaces      = "replaces"
	LinkVersion       = "version"
)

const (
	RoleArtist         = "artist"
	RoleComposer       = "composer"
	RoleLyricist       = "lyricist"
	RoleOriginalArtist = "original_artist"
	RoleRemixer        = "remixer"
)

const (
	PlaylistHistory  = "history"
	PlaylistHotCues  = "hotcues"
	PlaylistPlaylist = "playlist"
	PlaylistTag      = "tag"
)

type Library struct {
	Albums        []Album
	Analyses      []Analysis
	Artists       []Artist
	Assets        []Asset
	CatalogTracks []CatalogTrack
	Catalogs      []Catalog
	Cues          []Cue
	Meta          []Meta
	PlaylistItems []PlaylistItem
	Playlists     []Playlist
	TrackArtists  []TrackArtist
	TrackLinks    []TrackLink
	Tracks        []Track
}

func NewID() string {
	return uuid.Must(uuid.NewV7()).String()
}

func NewAsset(trackUUID *string, kind, path string, data []byte) Asset {
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	size := int64(len(data))
	return Asset{Data: data, Kind: kind, Path: path, Sha256: &sha, Size: &size, TrackUuid: trackUUID, Uuid: NewID()}
}

func list[T any](err *error, what string, f func() ([]T, error)) []T {
	if *err != nil {
		return nil
	}
	v, e := f()
	*err = errors.Wrapf(e, "cdb: load %s", what)
	return v
}

func Load(ctx context.Context, db DBTX) (Library, error) {
	q := New(db)
	var err error
	lib := Library{
		Albums:        list(&err, "albums", func() ([]Album, error) { return q.ListAlbums(ctx) }),
		Analyses:      list(&err, "analyses", func() ([]Analysis, error) { return q.ListAnalyses(ctx) }),
		Artists:       list(&err, "artists", func() ([]Artist, error) { return q.ListArtists(ctx) }),
		Assets:        list(&err, "assets", func() ([]Asset, error) { return q.ListAssets(ctx) }),
		CatalogTracks: list(&err, "catalog tracks", func() ([]CatalogTrack, error) { return q.ListCatalogTracks(ctx) }),
		Catalogs:      list(&err, "catalogs", func() ([]Catalog, error) { return q.ListCatalogs(ctx) }),
		Cues:          list(&err, "cues", func() ([]Cue, error) { return q.ListCues(ctx) }),
		Meta:          list(&err, "meta", func() ([]Meta, error) { return q.ListMeta(ctx) }),
		PlaylistItems: list(&err, "playlist items", func() ([]PlaylistItem, error) { return q.ListPlaylistItems(ctx) }),
		Playlists:     list(&err, "playlists", func() ([]Playlist, error) { return q.ListPlaylists(ctx) }),
		TrackArtists:  list(&err, "track artists", func() ([]TrackArtist, error) { return q.ListTrackArtists(ctx) }),
		TrackLinks:    list(&err, "track links", func() ([]TrackLink, error) { return q.ListTrackLinks(ctx) }),
		Tracks:        list(&err, "tracks", func() ([]Track, error) { return q.ListTracks(ctx) }),
	}
	return lib, err
}

func each[T any](items []T, what string, f func(T) error) error {
	for _, item := range items {
		if err := f(item); err != nil {
			return errors.Wrapf(err, "cdb: save %s", what)
		}
	}
	return nil
}

func Save(ctx context.Context, db DBTX, lib Library) error {
	q := New(db)
	for _, save := range []func() error{
		func() error {
			return each(lib.Meta, "meta", func(v Meta) error { return q.PutMeta(ctx, PutMetaParams(v)) })
		},
		func() error {
			return each(lib.Artists, "artist", func(v Artist) error { return q.InsertArtist(ctx, InsertArtistParams(v)) })
		},
		func() error {
			return each(lib.Albums, "album", func(v Album) error { return q.InsertAlbum(ctx, InsertAlbumParams(v)) })
		},
		func() error {
			return each(lib.Tracks, "track", func(v Track) error { return q.InsertTrack(ctx, InsertTrackParams(v)) })
		},
		func() error {
			return each(lib.TrackArtists, "track artist", func(v TrackArtist) error { return q.InsertTrackArtist(ctx, InsertTrackArtistParams(v)) })
		},
		func() error {
			return each(lib.TrackLinks, "track link", func(v TrackLink) error { return q.InsertTrackLink(ctx, InsertTrackLinkParams(v)) })
		},
		func() error {
			return each(lib.Catalogs, "catalog", func(v Catalog) error { return q.InsertCatalog(ctx, InsertCatalogParams(v)) })
		},
		func() error {
			return each(lib.CatalogTracks, "catalog track", func(v CatalogTrack) error { return q.InsertCatalogTrack(ctx, InsertCatalogTrackParams(v)) })
		},
		func() error {
			return each(lib.Analyses, "analysis", func(v Analysis) error { return q.InsertAnalysis(ctx, InsertAnalysisParams(v)) })
		},
		func() error {
			return each(lib.Cues, "cue", func(v Cue) error { return q.InsertCue(ctx, InsertCueParams(v)) })
		},
		func() error {
			return each(lib.Assets, "asset", func(v Asset) error { return q.InsertAsset(ctx, InsertAssetParams(v)) })
		},
		func() error {
			return each(lib.Playlists, "playlist", func(v Playlist) error { return q.InsertPlaylist(ctx, InsertPlaylistParams(v)) })
		},
		func() error {
			return each(lib.PlaylistItems, "playlist item", func(v PlaylistItem) error { return q.InsertPlaylistItem(ctx, InsertPlaylistItemParams(v)) })
		},
	} {
		if err := save(); err != nil {
			return err
		}
	}
	return nil
}

func (lib Library) Track(trackUUID string) Library {
	var out Library
	artists := map[string]bool{}
	for _, t := range lib.Tracks {
		if t.Uuid != trackUUID {
			continue
		}
		out.Tracks = append(out.Tracks, t)
		for _, a := range lib.Albums {
			if t.AlbumUuid != nil && a.Uuid == *t.AlbumUuid {
				out.Albums = append(out.Albums, a)
				if a.ArtistUuid != nil {
					artists[*a.ArtistUuid] = true
				}
			}
		}
	}
	for _, ta := range lib.TrackArtists {
		if ta.TrackUuid == trackUUID {
			out.TrackArtists = append(out.TrackArtists, ta)
			artists[ta.ArtistUuid] = true
		}
	}
	for _, a := range lib.Artists {
		if artists[a.Uuid] {
			out.Artists = append(out.Artists, a)
		}
	}
	for _, a := range lib.Analyses {
		if a.TrackUuid == trackUUID {
			out.Analyses = append(out.Analyses, a)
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

func (lib Library) Resolve(trackUUID string) string {
	seen := map[string]bool{}
	for !seen[trackUUID] {
		seen[trackUUID] = true
		next := ""
		for _, l := range lib.TrackLinks {
			if l.Kind == LinkReplaces && l.OtherUuid == trackUUID {
				next = l.TrackUuid
			}
		}
		if next == "" {
			break
		}
		trackUUID = next
	}
	return trackUUID
}
