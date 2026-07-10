package state

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

const (
	driverName        = "sqlite"
	gooseDialect      = "sqlite3"
	migrationsDir     = "migrations"
	busyTimeoutMS     = 5000
	latestVersion     = int64(1)
	gooseVersionTable = "goose_db_version"
)

var (
	// ErrSchemaNewer indicates the database was migrated by a newer Sheepdog
	// binary. Runtime code must fail closed rather than attempting down migrations
	// or using a schema it does not understand.
	ErrSchemaNewer = errors.New("state database schema is newer than this binary")

	//go:embed migrations/*.sql
	embeddedMigrations embed.FS
)

// NewerSchemaError carries the database and binary schema versions for callers
// that need to branch or render a precise diagnostic.
type NewerSchemaError struct {
	DBVersion     int64
	BinaryVersion int64
}

func (e *NewerSchemaError) Error() string {
	return fmt.Sprintf("%v: database version %d, binary supports %d", ErrSchemaNewer, e.DBVersion, e.BinaryVersion)
}

func (e *NewerSchemaError) Unwrap() error {
	return ErrSchemaNewer
}

// Open opens a SQLite state database, applies embedded forward Goose migrations,
// and returns a ready-to-use handle. If migration or compatibility checks fail,
// the handle is closed before returning and must not be used by callers.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open(driverName, path)
	if err != nil {
		return nil, fmt.Errorf("open state sqlite database: %w", err)
	}
	db.SetMaxOpenConns(1)

	ok := false
	defer func() {
		if !ok {
			_ = db.Close()
		}
	}()

	if err := configureSQLite(ctx, db); err != nil {
		return nil, err
	}

	provider, err := migrationProvider(db)
	if err != nil {
		return nil, fmt.Errorf("prepare state migrations: %w", err)
	}

	if err := rejectNewerSchema(ctx, provider); err != nil {
		return nil, err
	}

	if _, err := provider.Up(ctx); err != nil {
		return nil, fmt.Errorf("apply state migrations: %w", err)
	}

	if err := rejectNewerSchema(ctx, provider); err != nil {
		return nil, err
	}

	ok = true
	return db, nil
}

// LatestVersion returns the highest schema migration version embedded in this
// binary. It is exported for tests and generated-code checks.
func LatestVersion() int64 {
	return latestVersion
}

func configureSQLite(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`PRAGMA busy_timeout=%d;`, busyTimeoutMS)); err != nil {
		return fmt.Errorf("set sqlite busy timeout: %w", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=WAL;`); err != nil {
		return fmt.Errorf("enable sqlite WAL mode: %w", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=ON;`); err != nil {
		return fmt.Errorf("enable sqlite foreign keys: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping state sqlite database: %w", err)
	}
	return nil
}

func migrationProvider(db *sql.DB) (*goose.Provider, error) {
	migrations, err := fs.Sub(embeddedMigrations, migrationsDir)
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.Dialect(gooseDialect), db, migrations)
}

func rejectNewerSchema(ctx context.Context, provider *goose.Provider) error {
	version, err := provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read state schema version: %w", err)
	}
	if version > latestVersion {
		return &NewerSchemaError{DBVersion: version, BinaryVersion: latestVersion}
	}
	return nil
}
