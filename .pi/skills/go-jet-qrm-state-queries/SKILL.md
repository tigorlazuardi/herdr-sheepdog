---
name: go-jet-qrm-state-queries
description: Write, refactor, or review herdr-sheepdog state database queries using Go-Jet SQL builders, Query Result Mapping (QRM), and Jet custom expressions/functions/operators. Use whenever touching internal/state domain queries, Go-Jet generated tables/models, qrm loads, replacing raw SQL in the state package, or needing a SQL function/operator Jet does not support directly.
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

## Expressions quick reference

Follow Go-Jet Expressions wiki: <https://github.com/go-jet/jet/wiki/Expressions>.

Use typed expressions, not strings. If code does not compile, Jet found a type mismatch before runtime.

Common state-query constructors:
- `String(value)` for SQLite text timestamps, IDs, enums, runner kinds, pane IDs.
- `Int(value)` / `Int64(value)` for counters, limits, schema-ish numeric values.
- `Bool(value)` for boolean logic where present.
- `NULL` for SQL null and `DEFAULT` when inserting defaulted columns.
- `STAR` only for count/debug patterns; prefer generated columns for QRM loads.

Common operators:
- Comparisons: `EQ`, `NOT_EQ`, `LT`, `LT_EQ`, `GT`, `GT_EQ`, `BETWEEN`, `NOT_BETWEEN`.
- Boolean composition: method `AND`/`OR` for short clauses; global `AND(...)` / `OR(...)` for readable multi-line conditions.
- String matching: `LIKE`, `NOT_LIKE` when actually needed; avoid ad-hoc unsupported operators unless wrapped as below.
- Arithmetic: `ADD`, `SUB`, `MUL`, `DIV`, `MOD` for counters/attempts when needed.
- Row tuples: `ROW(a, b).IN(ROW(...), ROW(...))` for composite-key conditions.

Type wrappers vs SQL casts:
- `StringExp(exp)`, `IntExp(exp)`, `BoolExp(exp)`, etc. tell Go-Jet the expression type without changing generated SQL.
- `CAST(exp).AS_TEXT()`, `CAST(exp).AS_INTEGER()`, etc. generate an actual SQL `CAST`.
- Use wrappers for scalar subqueries/custom expressions whose type Jet cannot infer; use `CAST` only when SQLite must convert at runtime.

## Dynamic conditions

Follow Go-Jet FAQ: <https://github.com/go-jet/jet/wiki/FAQ#how-to-construct-dynamic-condition>.

Build optional filters by starting with `Bool(true)` and adding typed predicates. Use this only when conditions are actually dynamic; static queries should write the predicate directly.

```go
condition := Bool(true)
if targetID != "" {
    condition = condition.AND(table.FailureEpisode.TargetID.EQ(String(targetID)))
}
if state != "" {
    condition = condition.AND(table.FailureEpisode.State.EQ(String(state)))
}
if dueBefore != "" {
    condition = condition.AND(table.FailureEpisode.DueAt.LT_EQ(String(dueBefore)))
}

stmt := SELECT(table.FailureEpisode.AllColumns).
    FROM(table.FailureEpisode).
    WHERE(condition)
```

Rules:
- Prefer direct predicates for fixed conditions; dynamic condition helpers are not a default abstraction.
- Every optional branch must append a typed Jet expression, never raw SQL text.
- Empty-filter semantics must be explicit: `Bool(true)` means no filter; `Bool(false)` means match none.
- Group complex conditions with global `AND(...)` / `OR(...)` when it makes precedence clearer.

```go
projection := ProjectionList{table.FailureEpisode.ID, table.FailureEpisode.State}
if includeTiming {
    projection = append(projection, table.FailureEpisode.DueAt)
}
```

## Dynamic projection lists

Follow Go-Jet FAQ: <https://github.com/go-jet/jet/wiki/FAQ#how-to-construct-dynamic-projection-list>.

Build a `ProjectionList` from an allowlist of generated columns/expressions. Do not pass unchecked user strings into SQL.

```go
projection := ProjectionList{}
for _, name := range requestedColumns {
    switch name {
    case table.FailureEpisode.ID.Name():
        projection = append(projection, table.FailureEpisode.ID)
    case table.FailureEpisode.State.Name():
        projection = append(projection, table.FailureEpisode.State)
    case table.FailureEpisode.DueAt.Name():
        projection = append(projection, table.FailureEpisode.DueAt)
    }
}
if len(projection) == 0 {
    projection = table.FailureEpisode.AllColumns
}

stmt := SELECT(projection).FROM(table.FailureEpisode)
```

Rules:
- Use dynamic projections only when required by variable caller output; otherwise prefer static projections (`AllColumns` or explicit columns).
- Dynamic projection must be allowlist-only; unknown column names are ignored or rejected before statement build.
- QRM destination must match every possible projection. If projection varies, use a custom destination with pointer fields or split into static queries.
- Never use raw SQL to splice column names.

QRM alias rule:
- Generated columns already alias as `table.column` and map to generated model fields.
- Custom expressions must use `.AS(...)` with an alias matching the destination field/tag.
- Raw expressions loaded by QRM still need correct aliases; no alias means no reliable mapping.

## Dynamic IN / NOT_IN lists

Follow Go-Jet FAQ: <https://github.com/go-jet/jet/wiki/FAQ#how-to-use-innot_in-with-dynamic-list-of-values>.

For dynamic `IN`/`NOT_IN`, build a `[]Expression`; do not pass raw Go slices directly.

```go
ids := []string{"target-1", "target-2"}
exprs := make([]Expression, 0, len(ids))
for _, id := range ids {
    exprs = append(exprs, String(id))
}

stmt := SELECT(
    table.FailureEpisode.AllColumns,
).FROM(
    table.FailureEpisode,
).WHERE(
    table.FailureEpisode.TargetID.IN(exprs...),
)
```

For integer IDs/counters, append `Int(...)` / `Int64(...)` into the same `[]Expression` pattern.

For composite key membership, use `ROW`:

```go
condition := ROW(table.FailureEpisode.TargetID, table.FailureEpisode.State).IN(
    ROW(String("target-1"), String(EpisodeStateDue)),
    ROW(String("target-2"), String(EpisodeStateWaiting)),
)
```

Rules:
- Empty dynamic list must be handled before building the `IN` predicate; pick explicit semantics (`Bool(false)` for match-none, `Bool(true)` for no filter) and document it in code when non-obvious.
- `[]Expression` is required by current Jet v2; typed slices like `[]StringExpression` or `[]string` will not compile.
- Do not use raw SQL just to express dynamic `IN`/`NOT_IN`.

## Custom functions and unsupported operators

Follow Go-Jet FAQ: <https://github.com/go-jet/jet/wiki/FAQ#how-to-use-customor-currently-unsupported-functions-and-operators>.

Fallback ladder, in order:

1. **Scalar function:** wrap Jet `Func` and cast to the right expression type.

   ```go
   func SQLITE_DATETIME(value StringExpression) StringExpression {
       return StringExp(Func("datetime", value))
   }
   ```

   Use when the function returns one scalar value and can appear in projection, condition, or assignment.

2. **Unsupported operator:** wrap `CustomExpression` + `Token`, returning the right expression type.

   ```go
   func ILIKE(lhs, rhs StringExpression) BoolExpression {
       return BoolExp(CustomExpression(lhs, Token("ILIKE"), rhs))
   }
   ```

3. **Raw expression fallback:** use `Raw(...).AS(...)` only when `Func` or `CustomExpression` cannot express the thing. Keep it as a single expression inside a Jet statement, not a whole raw statement.

   ```go
   SELECT(
       Raw("datetime(#ts, '+1 hour')", RawArgs{"#ts": timestamp}).AS("shifted_at"),
   )
   ```

4. **Raw statement fallback:** last resort only. It loses Jet type-safety and projection safety. For set-returning functions, Go-Jet FAQ permits `RawStatement` wrapped in a CTE, then joining the CTE from a normal Jet statement. In this repo, any `RawStatement` in runtime state code needs an inline comment explaining why the previous rungs failed and must be reviewed as a low-tolerance exception.

Rules:
- Keep custom helpers tiny and local to `internal/state` unless reused.
- Return the narrowest Jet expression interface (`BoolExpression`, `StringExpression`, `IntegerExpression`, etc.).
- Never use raw strings for ordinary column comparisons, updates, deletes, inserts, or loads.
- Raw expression/statement aliases must still obey QRM mapping rules if loaded into a destination.

## Strictness

Enable this once during package/process init if tests tolerate it:

```go
func init() {
    qrm.GlobalConfig.StrictScan = true
}
```

`StrictScan` catches selected columns that do not map to destination fields. Do not enable `StrictFieldMapping` blindly; partial projections are valid for small custom row structs.

## Dot import + staticcheck/lint

Go-Jet uses a dot import `. "github.com/go-jet/jet/v2/sqlite"`. This trips ST1001 ("should not use dot imports") in both `make staticcheck` and `make lint`. Do NOT remove the dot import; whitelist the one jet package. This repo already has it configured:

- `staticcheck.conf` (snake_case key):
  ```
  checks = ["inherit"]
  dot_import_whitelist = ["github.com/go-jet/jet/v2/sqlite"]
  ```
- `.golangci.yml` v2 (kebab-case key — different from staticcheck.conf):
  ```yaml
  linters:
    settings:
      staticcheck:
        dot-import-whitelist:
          - github.com/go-jet/jet/v2/sqlite
  ```

Gotcha: standalone staticcheck uses `dot_import_whitelist`; golangci-lint v2 uses `dot-import-whitelist`. Both gates run, so both must be set. Whitelist only the jet sqlite package; never blanket-disable ST1001.

## Verification

After refactoring state queries, run:

```sh
make test-state
make generate-check
make verify
```

If `make verify` is too slow, at minimum run `make test-state` and `make generate-check`, then state which checks remain.
