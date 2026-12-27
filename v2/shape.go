package v2

import (
	"context"
	"database/sql"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
)

var (
	shapes   = map[int64]cdbfile.Shape{}
	shapesMu sync.Mutex
)

// ! shapeAt is the shape of a file at a minor version, made by applying the migrations up to it to an
// ! empty database.
func shapeAt(ctx context.Context, minor int64) (cdbfile.Shape, error) {
	shapesMu.Lock()
	defer shapesMu.Unlock()
	if s, ok := shapes[minor]; ok {
		return s, nil
	}
	known, err := migrations()
	if err != nil {
		return nil, err
	}
	db, err := cdbfile.OpenMemory()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	for _, m := range known[:minor+1] {
		if _, err := db.ExecContext(ctx, m.sql); err != nil {
			return nil, err
		}
	}
	s, err := cdbfile.ReadShape(ctx, db)
	if err == nil {
		shapes[minor] = s
	}
	return s, err
}

// ! validateShape reads the version before the shape, so that a migration that lands in between leaves
// ! more than the version asks for, which passes.
func validateShape(ctx context.Context, db DBTX) error {
	_, minor, err := cdbfile.Version(ctx, db)
	if err != nil {
		return err
	}
	latest, err := Minor()
	if err != nil {
		return err
	}
	expected, err := shapeAt(ctx, min(minor, latest))
	if err != nil {
		return err
	}
	actual, err := cdbfile.ReadShape(ctx, db)
	if err != nil {
		return err
	}
	return cdbfile.Contain(expected, actual)
}

// ! openMinor opens a file read-only. An older minor version gets temporary views that give it the tables
// ! and columns of the latest one, with the defaults a migration would fill in, so the same queries read every minor version and nothing is written.
func openMinor(ctx context.Context, path string, minor int64) (*sql.DB, error) {
	latest, err := Minor()
	if err != nil {
		return nil, err
	}
	if minor >= latest {
		return cdbfile.Open(path, "ro")
	}
	old, err := shapeAt(ctx, minor)
	if err != nil {
		return nil, err
	}
	current, err := shapeAt(ctx, latest)
	if err != nil {
		return nil, err
	}
	return cdbfile.OpenViews(path, minorViews(old, current))
}

func minorViews(old, current cdbfile.Shape) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(current)) {
		had, ok := old[name]
		if ok && len(had.Columns) == len(current[name].Columns) {
			continue
		}
		list := []string{"NULL AS rowid"}
		from := " WHERE 0"
		if ok {
			list = []string{"rowid AS rowid"}
			from = " FROM main." + cdbfile.Ident(name)
		}
		for _, c := range current[name].Columns {
			column := cdbfile.Ident(c.Name)
			if !slices.ContainsFunc(had.Columns, func(h cdbfile.Column) bool { return h.Name == c.Name }) {
				value, ok := current[name].Defaults[c.Name]
				if !ok {
					value = "NULL"
				}
				column = "(" + value + ") AS " + column
			}
			list = append(list, column)
		}
		b.WriteString("CREATE TEMP VIEW " + cdbfile.Ident(name) + " AS SELECT " + strings.Join(list, ", ") + from + ";\n")
	}
	return b.String()
}
