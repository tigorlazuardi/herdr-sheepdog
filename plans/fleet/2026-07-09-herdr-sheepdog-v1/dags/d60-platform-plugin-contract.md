# DAG Contract — d60-platform-plugin

**Fleet:** `2026-07-09-herdr-sheepdog-v1`; **captain:** `../FLEET.md`; **L2:** `dags/d60-platform-plugin.json`; **branch:** `fleet/herdr-sheepdog-v1/d60-platform-plugin`

## Model gate
Requires **`opus`** capability (low). State enum is capability marker: low uses frontier-model; standard uses worker-model. Concrete family is Codex via L2 assignments. Wrong capability: stop without progress. Caveman narration; normal code/commits/state/security notes.

## Goal and guardrails
Deliver implement atomic stable binary copy, drift detection and explicit scheduler update; run plugin/service black-box integration with temp sqlite and native smoke where available. Standalone verification: `make test-platform-plugin`. Normative product behavior: `plans/herdr-sheepdog/SPEC.mdx`. Preserve fail-closed safety, approved Go stack, no OTel claims, no browser, and real temporary-file SQLite where `needsDb=true`. No generic service/repository/usecase or utils layers.

## Done-condition
Every task edge gate, acceptance, and review passes; `make test-platform-plugin` passes; work and L2 state committed task-by-task to DAG branch.

## Review topology
frontier-model orchestrator reviews inline; no separate reviewer spawned. Review pass requires green `acceptanceResult`; reading code is insufficient. Last task carries full DAG integration check.

## No execution loop
Execute task-DAG once. Each task max two implementation attempts. A captain may re-dispatch only after judge feedback, and judge is bounded twice. Scheduling uses dependencies only. Worker HANDOVER does not count as attempt; save under `dags/d60-platform-plugin/handovers/` and continue with fresh worker.

## Seed knowledge
Go 1.26.5 release/CI, no-CGO normal/release; modernc SQLite/Goose/Jet; typed raw socket; urfave CLI/strict TOML; slog local status; fake socket + real temp SQLite black-box tests; stdlib tests; manifest version authority; safety rules from SPEC. Unknown safety semantics fail closed.

## Task-DAG

### Task t01-manifest — Implement public plugin manifest hooks/actions, SemVer/schema/version guards and immutable command contracts
- taskId: `t01-manifest`; dependsOn: `[]`; parallel group: `G1`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/plugin/...`
- Do: Implement public plugin manifest hooks/actions, SemVer/schema/version guards and immutable command contracts.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t02-services — Implement systemd user timer/service and launchd agent preview/setup/status/remove contracts, argv safety and overdue semantics
- taskId: `t02-services`; dependsOn: `["t01-manifest"]`; parallel group: `G2`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `go test ./internal/platform/...`
- Do: Implement systemd user timer/service and launchd agent preview/setup/status/remove contracts, argv safety and overdue semantics.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t03-stable-binary — Implement atomic stable binary copy, drift detection and explicit scheduler update; run plugin/service black-box integration with temp SQLite and native smoke where available (LAST TASK — DAG integration)
- taskId: `t03-stable-binary`; dependsOn: `["t02-services"]`; parallel group: `G3`
- tier: `codex-frontier-worker`; thinking: `high`; reviewer: `inline-frontier (L2 reviewer advisory: codex-frontier-reviewer)`
- checkCommand: `make test-platform-plugin`
- Do: Implement atomic stable binary copy, drift detection and explicit scheduler update; run plugin/service black-box integration with temp SQLite and native smoke where available.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.

## Execution protocol
Preflight branch/L2/tooling. d00 uses direct task checks while creating Make targets; every later DAG requires foundation `make verify`, fake Unix-socket harness, real temp-file SQLite harness, and CI config. Run unblocked tasks by dependencies, max parallel four. Worker commits source work. Orchestrator runs exact check, records acceptance/review/commit SHA, commits L2, then opens edge. On first failure return precise notes for attempt two; on second record failure and process only independently runnable work. Never weaken checks.

After tasks, rerun `make test-platform-plugin`, commit L2, report DAG_COMPLETE or DAG_FAILED. Judge receives only this contract and L2, evaluates objective acceptance and holistic goal, never runs commands. Verdict pass/fail/needs-fix is authority; captain controls bounded second judge attempt.

## Escalation
Workers→orchestrator. Orchestrator decides technical ambiguity and records context/decision/rationale/reversibility in assumptions. Captain receives status or genuine human-only hard-stop. No spinning; no GitHub mutation beyond captain's later optional branch push, and no auto-created PR.
