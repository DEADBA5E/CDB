package v2

import (
	"io/fs"
	"testing"
)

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
