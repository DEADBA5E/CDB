package v2

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
)

// ! Create is create as it goes on after it found the file empty.
func Create(ctx context.Context, db *sql.DB) (bool, error) { return apply(ctx, db, true) }

func SetMigrations(t *testing.T, files fs.FS) {
	t.Helper()
	old := migrationFiles
	migrationFiles = files
	resetShapes()
	t.Cleanup(func() {
		migrationFiles = old
		resetShapes()
	})
}

func resetShapes() {
	shapesMu.Lock()
	defer shapesMu.Unlock()
	clear(shapes)
}
