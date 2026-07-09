package sqlitetest

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

type TempDB struct {
	DB   *sql.DB
	Dir  string
	Path string
}

func Open(t testing.TB) *TempDB {
	t.Helper()

	dir, err := os.MkdirTemp("", "sqlitetest-*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	path := filepath.Join(dir, "state.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		cleanupDir(dir)
		t.Fatalf("open sqlite database: %v", err)
	}

	cleanup := func() {
		_ = db.Close()
		_ = os.RemoveAll(dir)
	}

	if _, err := db.Exec(`PRAGMA journal_mode=WAL;`); err != nil {
		cleanup()
		t.Fatalf("enable WAL mode: %v", err)
	}
	if err := db.Ping(); err != nil {
		cleanup()
		t.Fatalf("ping sqlite database: %v", err)
	}

	t.Cleanup(cleanup)
	return &TempDB{DB: db, Dir: dir, Path: path}
}

func (db *TempDB) MustFileExist() error {
	if _, err := os.Stat(db.Path); err != nil {
		return fmt.Errorf("stat sqlite file: %w", err)
	}
	return nil
}

func cleanupDir(path string) {
	_ = os.RemoveAll(path)
}
