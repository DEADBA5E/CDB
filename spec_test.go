package cdb_test

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/stretchr/testify/require"
)

const specPath = "doc/spec.md"

var (
	alterLine   = regexp.MustCompile(`(?m)^ALTER TABLE (\w+) ADD COLUMN "?(\w+)"? .*; -- (.+)$`)
	columnLine  = regexp.MustCompile(`^  "?(\w+)"? (?:BLOB|DATETIME|INTEGER|REAL|TEXT)\b`)
	commentTail = regexp.MustCompile(` -- (.+)$`)
	specSection = regexp.MustCompile(`(?s)(<!-- schema: .*? -->\n).*(<!-- /schema -->)`)
	update      = flag.Bool("update", false, "rewrite golden files")
)

func TestSpec(t *testing.T) {
	t.Run("schema", func(t *testing.T) {
		db, err := cdb.OpenMemory(t.Context())
		require.NoError(t, err)
		defer db.Close()
		data, err := os.ReadFile(specPath)
		require.NoError(t, err)
		got := string(data)
		parts := specSection.FindStringSubmatch(got)
		require.NotNil(t, parts, "no schema section")
		want := strings.Replace(got, parts[0], parts[1]+schemaDoc(t, db)+parts[2], 1)
		if *update {
			require.NoError(t, os.WriteFile(specPath, []byte(want), 0o644))
			return
		}
		require.True(t, want == got, "%s is stale; run go test . -run TestSpec -update", specPath)
	})
}

func schemaDoc(t *testing.T, db *sql.DB) string {
	t.Helper()
	var edges, sections strings.Builder
	added := alterComments(t)
	for _, table := range query(t, db, "SELECT name, sql FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name <> 'goose_db_version' ORDER BY rowid") {
		name := table[0]
		comments := schemaComments(table[1])
		for column, comment := range added[name] {
			comments[column] = comment
		}
		require.NotEmpty(t, comments[""], "%s has no comment", name)
		fmt.Fprintf(&sections, "\n### `%s`\n\n%s\n\n| Field | Type | Description |\n| --- | --- | --- |\n", name, comments[""])
		for _, c := range query(t, db, `SELECT name, type || CASE WHEN pk THEN ', primary key' WHEN "notnull" THEN ', required' ELSE '' END FROM pragma_table_info(?) ORDER BY cid`, name) {
			require.NotEmpty(t, comments[c[0]], "%s.%s has no comment", name, c[0])
			fmt.Fprintf(&sections, "| `%s` | %s | %s |\n", c[0], c[1], comments[c[0]])
		}
		for _, fk := range query(t, db, `SELECT "table", group_concat(columns, '; ' ORDER BY columns) FROM (SELECT "table", group_concat("from", ', ' ORDER BY seq) AS columns FROM pragma_foreign_key_list(?) GROUP BY id, "table") GROUP BY "table" ORDER BY "table"`, name) {
			fmt.Fprintf(&edges, "  %s -->|\"%s\"| %s\n", name, fk[1], fk[0])
		}
	}
	return "\n```mermaid\nflowchart TB\n" + edges.String() + "```\n" + sections.String() + "\n"
}

// ! alterComments reads the comments of added columns from the migrations, since SQLite keeps only the
// ! column definition of an ALTER TABLE statement.
func alterComments(t *testing.T) map[string]map[string]string {
	t.Helper()
	names, err := filepath.Glob("migrations/*.sql")
	require.NoError(t, err)
	out := map[string]map[string]string{}
	for _, name := range names {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		for _, m := range alterLine.FindAllStringSubmatch(string(data), -1) {
			if out[m[1]] == nil {
				out[m[1]] = map[string]string{}
			}
			out[m[1]][m[2]] = m[3]
		}
	}
	return out
}

func schemaComments(stmt string) map[string]string {
	comments := map[string]string{}
	var column string
	for line := range strings.Lines(stmt) {
		line = strings.TrimSuffix(line, "\n")
		if m := columnLine.FindStringSubmatch(line); m != nil {
			column = m[1]
		}
		if m := commentTail.FindStringSubmatch(line); m != nil {
			comments[column] = m[1]
		}
	}
	return comments
}

func query(t *testing.T, db *sql.DB, q string, args ...any) [][2]string {
	t.Helper()
	rows, err := db.Query(q, args...)
	require.NoError(t, err)
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var r [2]string
		require.NoError(t, rows.Scan(&r[0], &r[1]))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}
