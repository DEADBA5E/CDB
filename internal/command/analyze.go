package command

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/DEADBA5E/CDB/cli"
	"github.com/DEADBA5E/CDB/itunes"
	cdb "github.com/DEADBA5E/CDB/v2"
	"github.com/cockroachdb/errors"
)

const (
	analyzer        = "deadbea7"
	analyzerInstall = "go install github.com/DEADBA5E/DEADBEA7/cmd/deadbea7@latest"
	maxLine         = 1 << 20
	progressEvery   = 5 * time.Second
)

var analyzed = regexp.MustCompile(`^\s+\S+ (\d+)/(\d+) `)

func isXML(path string) bool { return strings.EqualFold(filepath.Ext(path), ".xml") }

func (t tool) itunes(ctx context.Context, xml, out string, analyze, verbose bool) error {
	var skipped itunes.Skipped
	return t.importFile(ctx, xml, out, analyze, itunes.ErrImported, "keep the library in the iTunes folder or next to a link to its media folder", func(db *sql.DB) (c cdb.Catalog, err error) {
		c, skipped, err = itunes.Import(ctx, db, xml)
		return c, err
	}, func() { t.skipped(skipped, verbose) })
}

// ! importFile saves a library export into out as a new catalog with imp, and then reports what it
// ! skipped and analyzes the library. A library made for an import that fails is removed. keep says
// ! where to keep the library when none of its track files can be found to analyze.
func (t tool) importFile(ctx context.Context, src, out string, analyze bool, imported error, keep string, imp func(*sql.DB) (cdb.Catalog, error), report func()) error {
	_, statErr := os.Stat(out)
	db, err := cdb.Open(ctx, out)
	if err != nil {
		return err
	}
	catalog, err := imp(db)
	switch {
	case errors.Is(err, imported) && analyze:
		fmt.Fprintf(t.out, "%s\n  already imported from %s\n", out, src)
	case err != nil:
		err = errors.CombineErrors(err, db.Close())
		if os.IsNotExist(statErr) {
			_ = os.Remove(out)
		}
		return err
	default:
		var tracks, playlists int
		err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM catalog_tracks WHERE catalog_uuid=?1), (SELECT count(*) FROM catalog_playlists WHERE catalog_uuid=?1)`,
			catalog.Uuid).Scan(&tracks, &playlists)
		if err != nil {
			return errors.CombineErrors(err, db.Close())
		}
		fmt.Fprintf(t.out, "%s\n  %d tracks and %d playlists imported from %s\n", out, tracks, playlists, src)
		report()
	}
	reachable, err := filesUnder(ctx, db, filepath.Dir(out))
	if err = errors.CombineErrors(err, db.Close()); err != nil || !analyze {
		return err
	}
	if reachable {
		keep = ""
	}
	return t.analyze(ctx, out, keep)
}

// ! filesUnder looks for one track file that exists, so a library whose track paths lead nowhere is
// ! found before analyzing every track fails.
func filesUnder(ctx context.Context, db cdb.DBTX, root string) (bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT file_path FROM tracks WHERE file_path IS NOT NULL ORDER BY rowid")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return false, err
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err == nil {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ! analyze runs deadbea7 on the saved library, which DEADBEA7 builds on CDB and so can't be linked in.
// ! Its per-track lines become a short count; its errors and summary pass through. When none of the
// ! library's track files can be found, keep says where to keep the library instead.
func (t tool) analyze(ctx context.Context, library, keep string) error {
	bin, err := exec.LookPath(analyzer)
	if err != nil {
		fmt.Fprintf(t.err, "cdb: to analyze the library, install deadbea7: %s\n", analyzerInstall)
		return nil
	}
	if keep != "" {
		fmt.Fprintf(t.err, "cdb: no track files under %s to analyze; %s\n", filepath.Dir(library), keep)
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, "analyze", "-fill", library)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	cmd.Stderr = t.err
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.Wrap(err, "analyze")
	}
	if err := cmd.Start(); err != nil {
		return errors.Wrap(err, "analyze")
	}
	abs, _ := filepath.Abs(library)
	var shown time.Time
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		line := lines.Text()
		m := analyzed.FindStringSubmatch(line)
		switch {
		case m == nil && line != abs && line != library:
			fmt.Fprintln(t.out, line)
		case m != nil && (m[1] == m[2] || time.Since(shown) >= progressEvery):
			fmt.Fprintf(t.out, "  analyzing: %s of %s tracks\n", m[1], m[2])
			shown = time.Now()
		}
	}
	_, drainErr := io.Copy(io.Discard, stdout)
	err = errors.CombineErrors(errors.CombineErrors(lines.Err(), drainErr), cmd.Wait())
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) && ee.ExitCode() > 0 {
		return cli.ErrReported
	}
	return errors.Wrap(err, analyzer)
}
