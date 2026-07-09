# DAG Contract — d00-foundation

**Fleet:** `2026-07-09-herdr-sheepdog-v1`; **captain:** `../FLEET.md`; **L2:** `dags/d00-foundation.json`; **branch:** `fleet/herdr-sheepdog-v1/d00-foundation`

## Model gate
Requires **`sonnet`** capability (standard). State enum is capability marker: low uses frontier-model; standard uses worker-model. Concrete family is Codex via L2 assignments. Wrong capability: stop without progress. Caveman narration; normal code/commits/state/security notes.

## Goal and guardrails
Deliver add linux/macos ci, native race jobs, fmt/vet/staticcheck/curated golangci/generated drift/no-cgo verification; document make targets. Standalone verification: `make verify`. Normative product behavior: `plans/herdr-sheepdog/SPEC.mdx`. Preserve fail-closed safety, approved Go stack, no OTel claims, no browser, and real temporary-file SQLite where `needsDb=true`. No generic service/repository/usecase or utils layers.

## Done-condition
Every task edge gate, acceptance, and review passes; `make verify` passes; work and L2 state committed task-by-task to DAG branch.

## Review topology
worker-model orchestrator spawns separate `codex-reviewer` per task. Review pass requires green `acceptanceResult`; reading code is insufficient. Last task carries full DAG integration check.

## No execution loop
Execute task-DAG once. Each task max two implementation attempts. A captain may re-dispatch only after judge feedback, and judge is bounded twice. Scheduling uses dependencies only. Worker HANDOVER does not count as attempt; save under `dags/d00-foundation/handovers/` and continue with fresh worker.

## Seed knowledge
Go 1.26.5 release/CI, no-CGO normal/release; modernc SQLite/Goose/Jet; typed raw socket; urfave CLI/strict TOML; slog local status; fake socket + real temp SQLite black-box tests; stdlib tests; manifest version authority; safety rules from SPEC. Unknown safety semantics fail closed.

## Task-DAG

### Task t01-bootstrap — Create Go 1
- taskId: `t01-bootstrap`; dependsOn: `[]`; parallel group: `G1`
- tier: `codex-worker`; thinking: `low`; reviewer: `codex-reviewer`
- checkCommand: `test -f go.mod && test -f Makefile && test -f LICENSE && CGO_ENABLED=0 go test ./...`
- Do: Create Go 1.26.5 module/tool pins, capability package skeleton, MIT license, Make targets; no product schema.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t02-harness — Build black-box binary subprocess harness, fake raw Unix-socket Herdr server, real temporary-file SQLite helpers, fake clock/OS executor boundaries
- taskId: `t02-harness`; dependsOn: `["t01-bootstrap"]`; parallel group: `G2`
- tier: `codex-worker`; thinking: `medium`; reviewer: `codex-reviewer`
- checkCommand: `go test ./internal/testkit/...`
- Do: Build black-box binary subprocess harness, fake raw Unix-socket Herdr server, real temporary-file SQLite helpers, fake clock/OS executor boundaries.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.
### Task t03-ci — Add Linux/macOS CI, native race jobs, fmt/vet/staticcheck/curated golangci/generated drift/no-CGO verification; document make targets (LAST TASK — DAG integration)
- taskId: `t03-ci`; dependsOn: `["t02-harness"]`; parallel group: `G3`
- tier: `codex-worker`; thinking: `medium`; reviewer: `codex-reviewer`
- checkCommand: `make verify`
- Do: Add Linux/macOS CI, native race jobs, fmt/vet/staticcheck/curated golangci/generated drift/no-CGO verification; document make targets.
- Done when: implementation and failure-path tests complete; command passes.
- Touches: capability-specific packages/tests/config named by task; avoid unrelated product areas.

## Execution protocol
Preflight branch/L2/tooling. d00 uses direct task checks while creating Make targets; every later DAG requires foundation `make verify`, fake Unix-socket harness, real temp-file SQLite harness, and CI config. Run unblocked tasks by dependencies, max parallel four. Worker commits source work. Separate reviewer runs exact check, records acceptance/review/commit SHA, commits L2, then opens edge. On first failure return precise notes for attempt two; on second record failure and process only independently runnable work. Never weaken checks.

After tasks, rerun `make verify`, commit L2, report DAG_COMPLETE or DAG_FAILED. Judge receives only this contract and L2, evaluates objective acceptance and holistic goal, never runs commands. Verdict pass/fail/needs-fix is authority; captain controls bounded second judge attempt.

## Escalation
Workers→orchestrator. Orchestrator decides technical ambiguity and records context/decision/rationale/reversibility in assumptions. Captain receives status or genuine human-only hard-stop. No spinning; no GitHub mutation beyond captain's later optional branch push, and no auto-created PR.
