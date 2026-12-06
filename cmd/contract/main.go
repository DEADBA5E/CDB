package main

import (
	"context"
	"fmt"
	"os"

	"github.com/DEADBA5E/CDB"
	"golang.org/x/tools/txtar"
)

func main() {
	schema, err := cdb.Dump(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "contract:", err)
		os.Exit(1)
	}
	os.Stdout.Write(txtar.Format(&txtar.Archive{Files: []txtar.File{{Data: schema, Name: "db.sql"}}}))
}
