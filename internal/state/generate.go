package state

// Jet code generation uses state.Open so migrations remain the single source of
// truth for the generated table/model metadata. The generator creates and
// removes a temporary migrated SQLite database; only generated Go source is
// committed.
//
//go:generate go run ./internal/gen
