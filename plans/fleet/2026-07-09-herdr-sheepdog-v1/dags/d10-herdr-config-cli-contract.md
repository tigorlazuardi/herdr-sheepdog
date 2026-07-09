# DAG Contract — d10-herdr-config-cli

**Fleet:** `2026-07-09-herdr-sheepdog-v1`; **captain:** `../FLEET.md`; **L2:** `dags/d10-herdr-config-cli.json`; **branch:** `fleet/herdr-sheepdog-v1/d10-herdr-config-cli`

## Model gate
Requires **`opus`** capability (low). This DAG uses frontier-model routing because protocol/config/CLI failure behavior is a safety boundary. Concrete family is Codex via L2 assignments. Wrong capability: stop without progress. Caveman narration; normal code/commits/state/security notes.

## Goal and guardrails
Deliver implement slog stderr/stdout separation, redaction and versioned status shells; run protocol/config/cli black-box integration. Standalone verification: `make test-herdr-cli`. Normative product behavior: `plans/herdr-sheepdog/SPEC.mdx`. Preserve fail-closed safety, approved Go stack, no OTel claims, no browser, and real temporary-file SQLite where `needsDb=true`. Entire DAG is low/frontier because raw Herdr protocol fail-closed behavior and public config/CLI/error contracts are safety boundaries. No generic service/repository/usecase or utils layers.

## Done-condition
Every task edge gate, acceptance, and review passes; `make test-herdr-cli` passes; work and L2 state committed task-by-task to DAG branch.

## Review topology
frontier-model orchestrator reviews inline; L2 records `codex-frontier-reviewer` as advisory reviewer for consistency. Review pass requires green `acceptanceResult`; reading code is insufficient. Last task carries full DAG integration check.

## No execution loop
Execute task-DAG once. Each task max two implementation attempts. A captain may re-dispatch only after judge feedback, and judge is bounded twice. Scheduling uses dependencies only. Worker HANDOVER does not count as attempt; save under `dags/d10-herdr-config-cli/handovers/` and continue with fresh worker.

## Seed knowledge
Go 1.26.5 release/CI, no-CGO normal/release; modernc SQLite/Goose/Jet; typed raw socket; urfave CLI/strict TOML; slog local status; fake socket + real temp SQLite black-box tests; stdlib tests; manifest version authority; safety rules from SPEC. Unknown safety semantics fail closed.

## Task-DAG

### Task t01-protocol — Implement typed raw Unix-socket RPC/subscription client, schema fixture compatibility, default session and fail-closed unknown safety semantics
- taskId: `t01-protocol`; dependsOn: `[]`; parallel group: `G1`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/herdr/...`
- Do: Implement typed raw Unix-socket RPC/subscription client, schema fixture compatibility, default session and fail-closed unknown safety semantics.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t02-config-cli — Implement strict sparse TOML/defaults, urfave command tree, typed errors, exit/JSON error contract and version consistency shell
- taskId: `t02-config-cli`; dependsOn: `["t01-protocol"]`; parallel group: `G2`
- tier: `codex-frontier-worker`; thinking: `medium`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/config/... ./internal/command/...`
- Do: Implement strict sparse TOML/defaults, urfave command tree, typed errors, exit/JSON error contract and version consistency shell.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t03-observability — Implement slog stderr/stdout separation, redaction and versioned status shells; run protocol/config/CLI black-box integration (LAST TASK — DAG integration)
- taskId: `t03-observability`; dependsOn: `["t02-config-cli"]`; parallel group: `G3`
- tier: `codex-frontier-worker`; thinking: `medium`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `make test-herdr-cli`
- Do: Implement slog stderr/stdout separation, redaction and versioned status shells; run protocol/config/CLI black-box integration.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.

## Execution protocol
Preflight branch/L2/tooling. d00 uses direct task checks while creating Make targets; every later DAG requires foundation `make verify`, fake Unix-socket harness, real temp-file SQLite harness, and CI config. Run unblocked tasks by dependencies, max parallel four. Worker commits source work. Orchestrator runs exact check, records acceptance/review/commit SHA, commits L2, then opens edge. On first failure return precise notes for attempt two; on second record failure and process only independently runnable work. Never weaken checks.

After tasks, rerun `make test-herdr-cli`, commit L2, report DAG_COMPLETE or DAG_FAILED. Judge receives only this contract and L2, evaluates objective acceptance and holistic goal, never runs commands. Verdict pass/fail/needs-fix is authority; captain controls bounded second judge attempt.

## Escalation
Workers→orchestrator. Orchestrator decides technical ambiguity and records context/decision/rationale/reversibility in assumptions. Captain receives status or genuine human-only hard-stop. No spinning; no GitHub mutation beyond captain's later optional branch push, and no auto-created PR.
