package cdb

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
)

// ! openLevel opens a version 2 file read-only. One at an older level than this package knows gets
// ! temporary views that give it the tables and columns of the latest level: a column the file lacks
// ! reads as NULL, and a table it lacks as empty. Nothing is written, so it works on read-only media.
func openLevel(ctx context.Context, path string, level int64) (*sql.DB, error) {
	latest, err := head()
	if err != nil {
		return nil, err
	}
	if level >= latest {
		return openFile(path, "ro")
	}
	views, err := levelViews(ctx, level, latest)
	if err != nil {
		return nil, err
	}
	return openViews(path, views)
}

// ! levelViews selects every column of the latest level by name, so a view keeps the same columns
// ! even if the file is migrated while it is open.
func levelViews(ctx context.Context, level, latest int64) (string, error) {
	old, err := shapeAt(ctx, level)
	if err != nil {
		return "", err
	}
	current, err := shapeAt(ctx, latest)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(current)) {
		had, ok := old[name]
		columns := map[string]bool{}
		for _, c := range had.Columns {
			columns[c.Name] = true
		}
		if ok && len(columns) == len(current[name].Columns) {
			continue
		}
		list := []string{"rowid AS rowid"}
		if !ok {
			list = []string{"NULL AS rowid"}
		}
		for _, c := range current[name].Columns {
			if columns[c.Name] {
				list = append(list, sqlIdent(c.Name))
			} else {
				list = append(list, "NULL AS "+sqlIdent(c.Name))
			}
		}
		b.WriteString("CREATE TEMP VIEW " + sqlIdent(name) + " AS SELECT " + strings.Join(list, ", "))
		if ok {
			b.WriteString(" FROM main." + sqlIdent(name))
		} else {
			b.WriteString(" WHERE 0")
		}
		b.WriteString(";\n")
	}
	return b.String(), nil
}
