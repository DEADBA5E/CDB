// ! Package cdb tells which version of the CDB format a file has. Packages v1 and v2 open the files of
// ! each major version, and package migrate converts between them.
package cdb

import (
	"context"
	"fmt"

	"github.com/DEADBA5E/CDB/internal/cdbfile"
	"github.com/cockroachdb/errors"
)

type Version struct{ Major, Minor int64 }

func (v Version) String() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }

// ! FileVersion reads the version of a file without changing it. The version can be one that this module
// ! doesn't know.
func FileVersion(ctx context.Context, path string) (Version, error) {
	major, minor, err := cdbfile.Probe(ctx, path)
	if err == nil && major == 0 {
		err = errors.New("not a cdb file")
	}
	if err != nil {
		return Version{}, errors.Wrapf(err, "%s", path)
	}
	return Version{Major: major, Minor: minor}, nil
}
