---
name: go-jet-qrm-state-queries
description: Write, refactor, or review herdr-sheepdog state database queries using Go-Jet SQL builders and Query Result Mapping (QRM). Use whenever touching internal/state domain queries, Go-Jet generated tables/models, qrm loads, or replacing raw SQL in the state package.
---

# Go-Jet + QRM state queries

Use this before writing/refactoring/reviewing state database queries in `internal/state`.

## Hard rules

- Runtime state domain SQL uses Go-Jet builders, not handwritten SQL strings.
- `SELECT` loads use Jet statement QRM: `stmt.QueryContext(ctx, db, &dest)`.
- Single-row load: struct destination; handle `qrm.ErrNoRows` explicitly.
- List load: slice destination; let QRM map/group rows.
- Do not hand-scan `sql.Row`/`sql.Rows` for domain rows when QRM can load the shape.
- Do not use `jet.RawStatement` for domain queries. It loses type safety and makes aliases manual.
- Generated code stays in `internal/state/gen/{table,model}` and is committed. `make generate-check` remains drift gate.
- Raw SQL remains allowed only for SQLite/Goose control-plane: `PRAGMA`, `BEGIN IMMEDIATE`, `COMMIT`, `ROLLBACK`, migrations, version plumbing, generator bootstrap, and metadata tests.
- No repository/service/usecase abstraction layer just to hide Jet. State package functions can build statements directly.

## Imports

Prefer explicit table/model aliases plus dot-import Jet SQLite expressions:

```go
import (
    "errors"

    . "github.com/go-jet/jet/v2/sqlite"
    "github.com/go-jet/jet/v2/qrm"
    "github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/model"
    "github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/table"
)
```

Use only imports needed by the file. Keep `database/sql` if function signatures or transactions still use `*sql.DB` / `*sql.Conn`.

## QRM loading pattern

Generated tables alias columns as `table.column`; QRM maps those aliases into generated model structs.

```go
stmt := SELECT(
    table.FailureEpisode.AllColumns,
).FROM(
    table.FailureEpisode,
).WHERE(
    table.FailureEpisode.ID.EQ(String(episodeID)),
)

var episode model.FailureEpisode
if err := stmt.QueryContext(ctx, db, &episode); err != nil {
    if errors.Is(err, qrm.ErrNoRows) {
        return model.FailureEpisode{}, ErrEpisodeNotActive
    }
    return model.FailureEpisode{}, fmt.Errorf("read failure episode: %w", err)
}
```

Rules:
- Select generated columns (`AllColumns` or minimal generated columns) when loading generated models.
- If loading partial columns into a custom struct, alias fields using QRM-compatible names and tags.
- Add `sql:"primary_key"` to custom destination primary keys when grouping matters.
- For single scalar values, prefer a tiny custom struct loaded by QRM over `QueryRowContext().Scan()`:

```go
type episodeStateRow struct {
    State string `alias:"failure_episode.state"`
}

stmt := SELECT(table.FailureEpisode.State).FROM(table.FailureEpisode).WHERE(...)
var row episodeStateRow
err := stmt.QueryContext(ctx, db, &row)
```

## Exec pattern

Use Jet statement `ExecContext` for `INSERT`, `UPDATE`, and `DELETE`.

```go
stmt := table.OneShotOverride.
    INSERT(table.OneShotOverride.ID, table.OneShotOverride.EpisodeID, table.OneShotOverride.ResumeAt, table.OneShotOverride.CreatedAt).
    MODEL(model.OneShotOverride{
        ID:        id,
        EpisodeID: episodeID,
        ResumeAt:  formatTimestamp(resumeAt),
        CreatedAt: formatTimestamp(now),
    })

res, err := stmt.ExecContext(ctx, conn)
```

Then check `RowsAffected()` when semantics require exactly one row.

## Upsert / SQLite conflict

For SQLite `ON CONFLICT`, use Jet's conflict builder instead of string SQL. Keep the same business condition from the old query.

```go
stmt := table.RecoveryLease.
    INSERT(table.RecoveryLease.AllColumns).
    MODEL(model.RecoveryLease{ /* fields */ }).
    ON_CONFLICT(table.RecoveryLease.TargetID).
    DO_UPDATE(
        SET(
            table.RecoveryLease.SessionID.SET(table.RecoveryLease.EXCLUDED.SessionID),
            table.RecoveryLease.UpdatedAt.SET(table.RecoveryLease.EXCLUDED.UpdatedAt),
        ).WHERE(table.RecoveryLease.ExpiresAt.LT_EQ(String(nowText))),
    )
```

Check generated SQL with `stmt.DebugSql()` only while debugging; do not commit debug prints.

## Strictness

Enable this once during package/process init if tests tolerate it:

```go
func init() {
    qrm.GlobalConfig.StrictScan = true
}
```

`StrictScan` catches selected columns that do not map to destination fields. Do not enable `StrictFieldMapping` blindly; partial projections are valid for small custom row structs.

## Verification

After refactoring state queries, run:

```sh
make test-state
make generate-check
make verify
```

If `make verify` is too slow, at minimum run `make test-state` and `make generate-check`, then state which checks remain.
