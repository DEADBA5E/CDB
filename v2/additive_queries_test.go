package v2

import (
	"context"
	"database/sql"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/stretchr/testify/require"
)

type queryName string

type query struct {
	name  queryName
	sql   string
	write bool
}

// ! writesNewColumns lists the write queries that name a column a later minor version added, with the
// ! version they need. Every other write query must prepare at every version.
var writesNewColumns = map[queryName]struct {
	minor int64
	why   string
}{
	"InsertCatalogTrack": {minor: 2, why: "writes catalog_tracks.track_count and disc_count"},
	"InsertTrack":        {minor: 2, why: "writes tracks.track_count and disc_count"},
	"InsertWaveform":     {minor: 3, why: "writes waveforms.data_packed"},
	"UpsertCatalogTrack": {minor: 2, why: "writes catalog_tracks.track_count and disc_count"},
	"UpsertTrack":        {minor: 2, why: "writes tracks.track_count and disc_count"},
}

// ! readArguments gives each read query that takes arguments ones that find rows of the baseline fixture.
var readArguments = map[queryName][]any{
	"GetBeatGrid":                {"00000000-0000-7000-8000-000000001001"},
	"GetCatalogPlaylist":         {"00000000-0000-7000-8000-00000000f002"},
	"GetTrackSummaryByPath":      {"00000000-0000-7000-8000-00000000d001", "/Contents/original.mp3"},
	"GetWaveform":                {"00000000-0000-7000-8000-000000001001", "preview"},
	"ListActivityChanges":        {"00000000-0000-7000-8000-000000003001"},
	"ListAnalysisCues":           {"00000000-0000-7000-8000-000000001001"},
	"ListAnalysisPhrases":        {"00000000-0000-7000-8000-000000001001"},
	"ListPlaylistTrackSummaries": {"00000000-0000-7000-8000-00000000f002"},
	"ListPlaylistTracks":         {"00000000-0000-7000-8000-00000000f002"},
	"ListSelectedWaveforms":      {"preview"},
}

// ! sqlcQueries reads the queries sqlc generated from queries.sql, as the code runs them.
var sqlcQueries = sync.OnceValues(func() ([]query, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "queries.sql.go", nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []query
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			for _, value := range spec.(*ast.ValueSpec).Values {
				lit, ok := value.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					return nil, err
				}
				header, body, _ := strings.Cut(text, "\n")
				fields := strings.Fields(header)
				if len(fields) != 4 || fields[1] != "name:" {
					continue
				}
				out = append(out, query{name: queryName(fields[2]), sql: body, write: fields[3] == ":exec"})
			}
		}
	}
	return out, nil
})

// ! prepareWrites prepares the write queries a program at version minor runs.
func prepareWrites(ctx context.Context, conn *sql.Conn, minor int64) ([]Change, error) {
	queries, err := sqlcQueries()
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, q := range queries {
		if !q.write || writesNewColumns[q.name].minor > minor {
			continue
		}
		stmt, err := conn.PrepareContext(ctx, q.sql)
		if err != nil {
			changes = append(changes, Change{detail: err.Error(), kind: writeQueryFails, object: objectName(q.name)})
			continue
		}
		stmt.Close()
	}
	return changes, nil
}

type queryResult struct {
	columns []string
	rows    [][]string
}

// ! queriesAt runs every read query on a file of minor version level read through the views, as
// ! OpenReadOnly opens it, and prepares every write query on it as it is.
func queriesAt(t *testing.T, known []migration, level, latest int64) map[queryName]queryResult {
	t.Helper()
	ctx := t.Context()
	db, err := cdbfile.OpenMemory()
	require.NoError(t, err)
	defer db.Close()
	conn, err := db.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()
	fixture, err := os.ReadFile("../testdata/baseline/data.sql")
	require.NoError(t, err)
	for _, m := range known[:level+1] {
		_, err := conn.ExecContext(ctx, m.sql)
		require.NoError(t, err)
	}
	_, err = conn.ExecContext(ctx, string(fixture)+"; UPDATE catalogs SET uuid = '00000000-0000-7000-8000-00000000d000' WHERE kind = 'main'")
	require.NoError(t, err)
	queries, err := sqlcQueries()
	require.NoError(t, err)
	for _, q := range queries {
		if !q.write {
			continue
		}
		stmt, err := conn.PrepareContext(ctx, q.sql)
		need := writesNewColumns[q.name]
		if level >= need.minor {
			require.NoError(t, err, "write query %s at version 2.%d", q.name, level)
			stmt.Close()
		} else {
			require.Error(t, err, "write query %s prepares at version 2.%d, but writesNewColumns says it needs 2.%d because it %s", q.name, level, need.minor, need.why)
		}
	}
	if level < latest {
		old, err := shapeAt(ctx, level)
		require.NoError(t, err)
		current, err := shapeAt(ctx, latest)
		require.NoError(t, err)
		_, err = conn.ExecContext(ctx, minorViews(old, current))
		require.NoError(t, err)
	}
	results := map[queryName]queryResult{}
	for _, q := range queries {
		if q.write {
			continue
		}
		args := readArguments[q.name]
		require.Equal(t, strings.Count(q.sql, "?"), len(args), "readArguments for %s", q.name)
		rows, err := conn.QueryContext(ctx, q.sql, args...)
		require.NoError(t, err, "read query %s at version 2.%d", q.name, level)
		columns, err := rows.Columns()
		require.NoError(t, err)
		rows.Close()
		values, err := queryStrings(ctx, conn, q.sql, args...)
		require.NoError(t, err, "read query %s at version 2.%d", q.name, level)
		results[q.name] = queryResult{columns: columns, rows: values}
	}
	return results
}
