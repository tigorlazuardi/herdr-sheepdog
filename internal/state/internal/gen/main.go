// Command genstate opens a temporary migrated Sheepdog state database and asks
// Jet to regenerate the committed table/model packages from that live schema.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	jetsqlite "github.com/go-jet/jet/v2/generator/sqlite"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state"
)

func main() {
	ctx := context.Background()

	tmpDir, err := os.MkdirTemp("", "herdr-sheepdog-state-jet-*")
	if err != nil {
		fatalf("create temp dir: %v", err)
	}
	defer func() {
		if err := os.RemoveAll(tmpDir); err != nil {
			fmt.Fprintf(os.Stderr, "warning: remove temp dir %s: %v\n", tmpDir, err)
		}
	}()

	dbPath := filepath.Join(tmpDir, "state.db")
	db, err := state.Open(ctx, dbPath)
	if err != nil {
		fatalf("open migrated temp state database: %v", err)
	}
	defer func() { _ = db.Close() }()

	destDir := filepath.Join("gen")
	if err := os.RemoveAll(destDir); err != nil {
		fatalf("remove existing generated state directory: %v", err)
	}
	if err := jetsqlite.GenerateDB(db, destDir); err != nil {
		fatalf("generate Jet state packages: %v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
