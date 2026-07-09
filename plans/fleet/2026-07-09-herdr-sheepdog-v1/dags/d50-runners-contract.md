# DAG Contract — d50-runners

**Fleet:** `2026-07-09-herdr-sheepdog-v1`; **captain:** `../FLEET.md`; **L2:** `dags/d50-runners.json`; **branch:** `fleet/herdr-sheepdog-v1/d50-runners`

## Model gate
Requires **`opus`** capability (low). State enum is capability marker: low uses frontier-model; standard uses worker-model. Concrete family is Codex via L2 assignments. Wrong capability: stop without progress. Caveman narration; normal code/commits/state/security notes.

## Goal and guardrails
Deliver run hook, reconcile, daemon concurrently against fake socket and real temp sqlite; prove one injection and robust shutdown. Standalone verification: `make test-runners`. Normative product behavior: `plans/herdr-sheepdog/SPEC.mdx`. Preserve fail-closed safety, approved Go stack, no OTel claims, no browser, and real temporary-file SQLite where `needsDb=true`. No generic service/repository/usecase or utils layers.

## Done-condition
Every task edge gate, acceptance, and review passes; `make test-runners` passes; work and L2 state committed task-by-task to DAG branch.

## Review topology
frontier-model orchestrator reviews inline; no separate reviewer spawned. Review pass requires green `acceptanceResult`; reading code is insufficient. Last task carries full DAG integration check.

## No execution loop
Execute task-DAG once. Each task max two implementation attempts. A captain may re-dispatch only after judge feedback, and judge is bounded twice. Scheduling uses dependencies only. Worker HANDOVER does not count as attempt; save under `dags/d50-runners/handovers/` and continue with fresh worker.

## Seed knowledge
Go 1.26.5 release/CI, no-CGO normal/release; modernc SQLite/Goose/Jet; typed raw socket; urfave CLI/strict TOML; slog local status; fake socket + real temp SQLite black-box tests; stdlib tests; manifest version authority; safety rules from SPEC. Unknown safety semantics fail closed.

## Task-DAG

### Task t01-hook-reconcile — Implement Hook Worker and complete always-active Reconcile Run over live/waiting panes
- taskId: `t01-hook-reconcile`; dependsOn: `[]`; parallel group: `G1`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/runner/... -run "Test(Hook|Reconcile|Overdue)"`
- Do: Implement Hook Worker and complete always-active Reconcile Run over live/waiting panes.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t02-daemon — Implement optional subscription daemon resnapshot/reconnect/dedupe/live verification and stable identity moves
- taskId: `t02-daemon`; dependsOn: `["t01-hook-reconcile"]`; parallel group: `G2`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/runner/... -run "Test(Daemon|Reconnect|Snapshot|Dedupe|Move)"`
- Do: Implement optional subscription daemon resnapshot/reconnect/dedupe/live verification and stable identity moves.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t03-concurrent — Run hook, reconcile, daemon concurrently against fake socket and real temp SQLite; prove one injection and robust shutdown (LAST TASK — DAG integration)
- taskId: `t03-concurrent`; dependsOn: `["t02-daemon"]`; parallel group: `G3`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `make test-runners`
- Do: Run hook, reconcile, daemon concurrently against fake socket and real temp SQLite; prove one injection and robust shutdown.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.

## Execution protocol
Preflight branch/L2/tooling. d00 uses direct task checks while creating Make targets; every later DAG requires foundation `make verify`, fake Unix-socket harness, real temp-file SQLite harness, and CI config. Run unblocked tasks by dependencies, max parallel four. Worker commits source work. Orchestrator runs exact check, records acceptance/review/commit SHA, commits L2, then opens edge. On first failure return precise notes for attempt two; on second record failure and process only independently runnable work. Never weaken checks.

After tasks, rerun `make test-runners`, commit L2, report DAG_COMPLETE or DAG_FAILED. Judge receives only this contract and L2, evaluates objective acceptance and holistic goal, never runs commands. Verdict pass/fail/needs-fix is authority; captain controls bounded second judge attempt.

## Escalation
Workers→orchestrator. Orchestrator decides technical ambiguity and records context/decision/rationale/reversibility in assumptions. Captain receives status or genuine human-only hard-stop. No spinning; no GitHub mutation beyond captain's later optional branch push, and no auto-created PR.
