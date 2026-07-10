package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrationUpFromFresh(t *testing.T) {
	path := tempDBPath(t)
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open migrated database: %v", err)
	}
	defer func() { _ = db.Close() }()

	version := currentGooseVersion(t, db)
	if version != LatestVersion() {
		t.Fatalf("goose version = %d, want %d", version, LatestVersion())
	}
}

func TestMigrationIdempotent(t *testing.T) {
	path := tempDBPath(t)

	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close first db: %v", err)
	}

	db, err = Open(context.Background(), path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer func() { _ = db.Close() }()

	version := currentGooseVersion(t, db)
	if version != LatestVersion() {
		t.Fatalf("goose version = %d, want %d", version, LatestVersion())
	}

	var appliedRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM goose_db_version WHERE version_id = ? AND is_applied = 1`, LatestVersion()).Scan(&appliedRows); err != nil {
		t.Fatalf("count latest migration rows: %v", err)
	}
	if appliedRows != 1 {
		t.Fatalf("applied row count for latest version = %d, want 1", appliedRows)
	}
}

func TestMigrationFailsClosedOnDirectoryPath(t *testing.T) {
	// A directory path is a deterministic cross-platform failure for sql.Open +
	// PRAGMA setup. It exercises Open's fail-closed path without depending on
	// chmod behavior, which can vary when tests run as privileged users.
	path := t.TempDir()
	db, err := Open(context.Background(), path)
	if err == nil {
		if db != nil {
			_ = db.Close()
		}
		t.Fatal("Open succeeded for a directory path; want error")
	}
	if db != nil {
		t.Fatalf("Open returned non-nil db on failure: %#v", db)
	}
}

func TestSchemaTablesExist(t *testing.T) {
	path := tempDBPath(t)
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open migrated database: %v", err)
	}
	defer func() { _ = db.Close() }()

	tables := tableNames(t, db)
	for _, name := range []string{"goose_db_version", "recovery_lease", "failure_episode", "one_shot_override"} {
		if !tables[name] {
			t.Fatalf("expected table %q to exist; got %v", name, tables)
		}
	}

	leaseColumns := columnNames(t, db, "recovery_lease")
	for _, name := range []string{"target_id", "session_id", "stable_terminal_id", "pane_id", "holder_id", "runner_kind", "acquired_at", "expires_at", "updated_at"} {
		if !leaseColumns[name] {
			t.Fatalf("expected recovery_lease column %q; got %v", name, leaseColumns)
		}
	}

	episodeColumns := columnNames(t, db, "failure_episode")
	for _, forbidden := range []string{"screen", "screen_content", "prompt", "prompt_content", "evidence_text"} {
		if episodeColumns[forbidden] {
			t.Fatalf("failure_episode must not persist terminal content column %q", forbidden)
		}
	}
	for _, name := range []string{"id", "target_id", "adapter", "failure_kind", "classification", "state", "attempts", "due_at", "last_outcome", "notified_at", "acknowledged_at", "superseded_at", "created_at", "updated_at"} {
		if !episodeColumns[name] {
			t.Fatalf("expected failure_episode column %q; got %v", name, episodeColumns)
		}
	}
}

func TestNewerSchemaRejected(t *testing.T) {
	path := tempDBPath(t)
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open migrated database: %v", err)
	}
	futureVersion := LatestVersion() + 1
	if _, err := db.Exec(`INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)`, futureVersion); err != nil {
		_ = db.Close()
		t.Fatalf("insert fake future goose version: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close seeded db: %v", err)
	}

	db, err = Open(context.Background(), path)
	if err == nil {
		if db != nil {
			_ = db.Close()
		}
		t.Fatal("Open succeeded for newer schema; want error")
	}
	if !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("Open error = %v, want ErrSchemaNewer", err)
	}
	var newerErr *NewerSchemaError
	if !errors.As(err, &newerErr) {
		t.Fatalf("Open error type = %T, want *NewerSchemaError", err)
	}
	if newerErr.DBVersion != futureVersion || newerErr.BinaryVersion != LatestVersion() {
		t.Fatalf("newer error versions = db %d binary %d, want db %d binary %d", newerErr.DBVersion, newerErr.BinaryVersion, futureVersion, LatestVersion())
	}
	if db != nil {
		t.Fatalf("Open returned non-nil db on newer schema: %#v", db)
	}

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer func() { _ = raw.Close() }()
	if version := currentGooseVersion(t, raw); version != futureVersion {
		t.Fatalf("goose version after rejected open = %d, want untouched future version %d", version, futureVersion)
	}
}

func tempDBPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "state-test-*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "state.sqlite")
}

func currentGooseVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var version int64
	if err := db.QueryRow(`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`).Scan(&version); err != nil {
		t.Fatalf("read goose version: %v", err)
	}
	return version
}

func tableNames(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	defer func() { _ = rows.Close() }()

	names := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		names[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table names: %v", err)
	}
	return names
}

func columnNames(t *testing.T, db *sql.DB, table string) map[string]bool {
	t.Helper()
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		t.Fatalf("query table info for %s: %v", table, err)
	}
	defer func() { _ = rows.Close() }()

	columns := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull int
		var defaultValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			t.Fatalf("scan table info for %s: %v", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table info for %s: %v", table, err)
	}
	return columns
}
