---
description: SQLite PRAGMA busy_timeout must be set before PRAGMA journal_mode=WAL on every new connection
paths:
  - "**/*.go"
---

When opening a `modernc.org/sqlite` (or any cgo-free SQLite driver) connection that will be shared across concurrent OS processes on the same file, set `PRAGMA busy_timeout=<ms>;` **before** `PRAGMA journal_mode=WAL;` on every new connection.

```go
// correct order
db.ExecContext(ctx, `PRAGMA busy_timeout=5000;`)
db.ExecContext(ctx, `PRAGMA journal_mode=WAL;`)
db.ExecContext(ctx, `PRAGMA foreign_keys=ON;`)
```

Rationale: a brand-new connection has `busy_timeout=0` by default. If `journal_mode=WAL` is the first statement and a concurrent process/connection briefly holds a lock during WAL-mode setup, SQLite returns `SQLITE_BUSY` ("database is locked") immediately instead of retrying — because the busy-timeout retry policy for *that* connection hasn't been configured yet. This causes real, intermittent (~30-40% observed) failures in multiprocess tests and production under load, while single-process/serial tests never surface it. Setting `busy_timeout` first ensures every subsequent statement on that connection — including the WAL-mode conversion itself — honors the retry window.

Found while implementing herdr-sheepdog `internal/state` recovery-lease multiprocess acquisition test (fleet run 2026-07-09-herdr-sheepdog-v1, DAG d20-state-store, task t03-leases-retention).
