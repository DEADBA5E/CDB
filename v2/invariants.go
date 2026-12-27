package v2

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/cockroachdb/errors"
)

var keys = map[string][]string{
	TableActivities:       {"uuid"},
	TableActivityChanges:  {"activity_uuid", "change_index"},
	TableAlbums:           {"uuid"},
	TableAnalyses:         {"uuid"},
	TableAnalysisFiles:    {"analysis_uuid", "kind"},
	TableArtists:          {"uuid"},
	TableArtworkFiles:     {"track_uuid", "file_index"},
	TableBeats:            {"analysis_uuid"},
	TableCatalogFiles:     {"uuid"},
	TableCatalogPlaylists: {"uuid"},
	TableCatalogTracks:    {"uuid"},
	TableCatalogs:         {"uuid"},
	TableCues:             {"analysis_uuid", "cue_index"},
	TablePhrases:          {"analysis_uuid", "phrase_index"},
	TableTracks:           {"uuid"},
	TableVBRInfo:          {"analysis_uuid"},
	TableWaveforms:        {"analysis_uuid", "waveform_id"},
}

type playlist struct {
	catalog   string
	hasTracks bool
	kind      string
	parent    string
}

func checkInvariants(ctx context.Context, db DBTX) error {
	var owners int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM catalogs WHERE kind='main'").Scan(&owners); err != nil {
		return err
	}
	if owners != 1 {
		return errors.New("cdb requires exactly one main catalog row")
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		columns := keys[name]
		conditions := make([]string, len(columns))
		for i, col := range columns {
			conditions[i] = cdbfile.Ident(col) + " IS NULL OR trim(" + cdbfile.Ident(col) + ")=''"
		}
		var invalid int
		err := db.QueryRowContext(ctx, "SELECT 1 FROM "+cdbfile.Ident(name)+" WHERE "+strings.Join(conditions, " OR ")+" LIMIT 1").Scan(&invalid)
		if err == nil {
			return errors.Errorf("%s requires nonempty keys: %s", name, strings.Join(columns, ", "))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return validatePlaylistTree(ctx, db)
}

func validatePlaylistTree(ctx context.Context, db DBTX) error {
	rows, err := db.QueryContext(ctx, "SELECT uuid,kind,coalesce(parent_uuid,''),catalog_uuid,EXISTS(SELECT 1 FROM catalog_playlist_tracks t WHERE t.playlist_uuid=p.uuid) FROM catalog_playlists p")
	if err != nil {
		return err
	}
	nodes := map[string]playlist{}
	for rows.Next() {
		var id string
		var p playlist
		if err := rows.Scan(&id, &p.kind, &p.parent, &p.catalog, &p.hasTracks); err != nil {
			rows.Close()
			return err
		}
		nodes[id] = p
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(nodes)) {
		p := nodes[id]
		if p.kind == "folder" && p.hasTracks {
			return errors.Errorf("folder %s cannot contain track entries", id)
		}
		if p.parent != "" {
			parent, ok := nodes[p.parent]
			// ! Device libraries encode folders as empty playlists.
			if !ok || parent.catalog != p.catalog || (parent.kind != "folder" && parent.hasTracks) {
				return errors.Errorf("playlist %s requires a folder parent in its catalog", id)
			}
		}
		chain := map[string]bool{}
		for cursor := id; cursor != "" && !done[cursor]; cursor = nodes[cursor].parent {
			if chain[cursor] {
				return errors.Errorf("playlist cycle at %s", cursor)
			}
			chain[cursor] = true
			if _, ok := nodes[cursor]; !ok {
				break
			}
		}
		for cursor := range chain {
			done[cursor] = true
		}
	}
	return nil
}

type ImplausibleTotal struct {
	Column string
	Table  string
	Uuid   string
}

var totals = map[string]string{"disc_count": "disc_number", "track_count": "track_number"}

// ! A total below its number is kept as the source has it, since the number or the total may be the
// ! wrong one. ImplausibleTotals lists those rows so a tool can point them out.
func ImplausibleTotals(ctx context.Context, db DBTX) ([]ImplausibleTotal, error) {
	var out []ImplausibleTotal
	for _, table := range []string{TableCatalogTracks, TableTracks} {
		for _, total := range slices.Sorted(maps.Keys(totals)) {
			rows, err := db.QueryContext(ctx, "SELECT uuid FROM "+cdbfile.Ident(table)+" WHERE "+cdbfile.Ident(total)+" < "+cdbfile.Ident(totals[total])+" ORDER BY rowid")
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				f := ImplausibleTotal{Column: total, Table: table}
				if err := rows.Scan(&f.Uuid); err != nil {
					return nil, errors.CombineErrors(err, rows.Close())
				}
				out = append(out, f)
			}
			if err := errors.CombineErrors(rows.Err(), rows.Close()); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}
