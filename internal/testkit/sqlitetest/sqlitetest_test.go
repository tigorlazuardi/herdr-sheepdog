package sqlitetest

import (
	"errors"
	"os"
	"testing"
)

func TestOpenCreatesRealFileBackedSQLite(t *testing.T) {
	t.Parallel()

	tempDB := Open(t)
	if err := tempDB.MustFileExist(); err != nil {
		t.Fatalf("MustFileExist returned error: %v", err)
	}

	if _, err := tempDB.DB.Exec(`CREATE TABLE scratch (id INTEGER PRIMARY KEY, value TEXT);`); err != nil {
		t.Fatalf("CREATE TABLE returned error: %v", err)
	}
	if _, err := tempDB.DB.Exec(`INSERT INTO scratch(value) VALUES ('hello');`); err != nil {
		t.Fatalf("INSERT returned error: %v", err)
	}

	var got string
	if err := tempDB.DB.QueryRow(`SELECT value FROM scratch WHERE id = 1;`).Scan(&got); err != nil {
		t.Fatalf("SELECT returned error: %v", err)
	}
	if got != "hello" {
		t.Fatalf("value = %q, want %q", got, "hello")
	}
}

func TestCleanupRemovesTempDir(t *testing.T) {
	var dir string

	t.Run("creates and cleans up", func(t *testing.T) {
		tempDB := Open(t)
		dir = tempDB.Dir
	})

	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("os.Stat(%q) error = %v, want not exist", dir, err)
	}
}

func TestClosedDatabaseReturnsError(t *testing.T) {
	t.Parallel()

	tempDB := Open(t)
	if err := tempDB.DB.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	if _, err := tempDB.DB.Exec(`SELECT 1;`); err == nil {
		t.Fatal("Exec returned nil error on closed DB, want error")
	}
}
