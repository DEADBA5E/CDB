package cdb

import "context"

func ReadShape(ctx context.Context, db DBTX) (any, error) {
	return readShape(ctx, db)
}
