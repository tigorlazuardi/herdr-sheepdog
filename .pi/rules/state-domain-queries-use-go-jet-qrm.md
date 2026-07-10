---
description: State domain queries must use Go-Jet builders and qrm for SELECT/load paths
paths:
  - internal/state/**/*.go
  - plans/herdr-sheepdog/**/*.mdx
  - plans/fleet/**/*.md
  - plans/fleet/**/*.json
---

Before writing, refactoring, or reviewing `internal/state` domain queries, load the repo skill `.pi/skills/go-jet-qrm-state-queries/SKILL.md`.

State domain database queries MUST use committed Go-Jet generated tables/models as the runtime query surface, following Go-Jet's Query Result Mapping (QRM) idioms.

Non-negotiables:
- Use Go-Jet SQL builders for state domain `SELECT`, `INSERT`, `UPDATE`, and `DELETE` statements in `internal/state`.
- Load `SELECT` results through Jet statement QRM methods: `stmt.QueryContext(ctx, db, &dest)` or `stmt.Query(db, &dest)`. The `db` may be `*sql.DB`, `*sql.Conn`, or `*sql.Tx` because Jet accepts `qrm.Queryable`/`qrm.Executable`.
- For single-row domain loads, use a struct destination and handle `qrm.ErrNoRows` explicitly. Do not replace it with manual `QueryRowContext(...).Scan(...)`.
- For list loads, use a slice destination and let QRM group/map rows. Do not iterate `sql.Rows` and hand-scan domain rows unless profiling proves QRM overhead is the bottleneck and the exception is documented in-code.
- Prefer generated model structs from `internal/state/gen/model` and generated tables from `internal/state/gen/table`. Select generated table columns (`table.FailureEpisode.AllColumns` or the minimal generated columns needed) so default aliases map cleanly to generated model fields.
- For custom destination structs, follow Go-Jet QRM alias rules: aliases must match `type.field` or tagged `alias:"..."` mappings; mark primary keys with `sql:"primary_key"` when grouping matters. Avoid custom destinations when generated models fit.
- For `INSERT`, prefer `MODEL`/`MODELS` with generated model structs when practical; otherwise use generated column/value builders. Avoid raw `VALUES` strings.
- Keep generated Jet code committed under `internal/state/gen`; `make generate-check` remains the drift gate.
- Keep Goose SQL migrations as schema authority; migrations stay raw SQL files.
- Raw SQL is allowed only for SQLite/Goose/control-plane operations that Jet does not own: `PRAGMA`, `BEGIN IMMEDIATE`, `COMMIT`, `ROLLBACK`, migration/version plumbing, generator bootstrap, and tests that explicitly inspect SQLite metadata.
- Do not add repository/service/usecase abstraction layers to hide this. State package functions can build and execute Jet statements directly.

Recommended QRM setup:
- Enable `qrm.GlobalConfig.StrictScan = true` once during package/process initialization so unused selected columns panic early in tests.
- Consider `StrictFieldMapping` only if destinations are designed for complete projection coverage; do not enable it blindly for partial-column queries.

Reason: Go-Jet generation without runtime Jet/qrm usage is dead weight. If Jet is in the stack, runtime state queries must use Jet statement builders and QRM loads so schema drift, selected columns, aliases, and loaded structs are checked through the generated surface instead of duplicated string SQL.
