package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	cdb "github.com/DEADBA5E/CDB"
	"github.com/DEADBA5E/CDB/internal/command"
	"golang.org/x/tools/txtar"
)

func main() {
	schema, err := dump(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "contract:", err)
		os.Exit(1)
	}
	os.Stdout.Write(txtar.Format(&txtar.Archive{Files: []txtar.File{
		{Data: []byte(command.New(io.Discard, io.Discard).Help()), Name: "cli.txt"},
		{Data: schema, Name: "db.sql"},
	}}))
}

func dump(ctx context.Context) ([]byte, error) {
	db, err := cdb.OpenMemory(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name != 'goose_db_version' AND name NOT LIKE 'sqlite_%' ORDER BY type, name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var stmt string
		if err := rows.Scan(&stmt); err != nil {
			return nil, err
		}
		b.WriteString(stmt + ";\n")
	}
	return []byte(b.String()), rows.Err()
}
