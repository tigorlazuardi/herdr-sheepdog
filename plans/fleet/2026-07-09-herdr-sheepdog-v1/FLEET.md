# Fleet Contract — 2026-07-09-herdr-sheepdog-v1

## Captain model — check FIRST
Requires worker-model **`gpt-5.4`**. If model differs, stop: switch to GPT-5.4 and restart same launch command. Caveman-compressed narration required for captain, orchestrators, judges; normal code, commits, state, security notes.

## Epic goal
Build safe Go 1.26 Herdr Sheepdog v1 exactly to normative [SPEC](../../herdr-sheepdog/SPEC.mdx): Claude/Codex recovery, fail-closed injection, durable local coordination, platform scheduling, verified release.

## Done-condition
All DAGs and judges pass; all L2 task acceptance passes; integration branch `fleet/herdr-sheepdog-v1-integration` includes every passed DAG branch and runs `make verify`; merge handoff committed. Human alone merges `main`.

## Critical guardrails
Single static executable; Go 1.26.5 CI/release; normal/release `CGO_ENABLED=0`. Raw typed Unix socket primary. modernc SQLite + embedded forward Goose + internal committed Jet output. Migration failure/newer DB fail closed before side effects. Strict TOML; slog/status local only, never OTel claims. Unknown safety semantics and unsupported agents fail closed. Real key events, global injection concurrency one, per-target leases. Capture local preview/redaction/0600/no upload. Manifest release authority. Four release targets, checksums/SBOM/provenance/size/license gates. No generic service/repository/usecase or utils package. Preserve SPEC safety and retention.

## Implementation strategy
Foundation first creates executable reflection. Herdr/config and state then proceed independently; migration/schema, recovery, injection, OS services, and release contracts stay low-tolerance under frontier-model orchestration. Classic integration PR, no flags, no automatic merge. Every task commits product work and L2 state task-by-task. Reference `herdr-claude-retry` is optional oracle, never CI dependency.

**Routing rationale:** d00 stays standard→sonnet for bounded scaffold work with separate Codex review. d10 is low→opus because raw Herdr protocol fail-closed behavior and public config/CLI/error contracts are safety boundaries. d20–d70 are low→opus due schema, safety state machine, terminal injection, service mutation, public manifest/distribution; low-tolerance assignments use Codex frontier family.

## Branch strategy
Repo has no commits. Human first commits current plans/docs as initial `main`. Captain then creates integration branch `fleet/herdr-sheepdog-v1-integration` from clean `main`, and per-DAG branches beneath `fleet/herdr-sheepdog-v1/<dagId>` from integration. The integration branch deliberately does not use the `fleet/herdr-sheepdog-v1` prefix as a complete ref, avoiding Git ref prefix collisions with per-DAG branches. Classic `pr-mr`, no feature flag. Push integration after success; offer manual PR URL/command, never auto-create. Human reviews and merges; never merge `main` automatically.

## Verification readiness
| Capability | Present | Contract |
|---|---:|---|
| CI tests | No initially | d00 creates Linux/macOS CI with tests and races |
| Integration harness | No initially | d00 creates binary/fake-socket harness |
| DB | Local | temp-file-sqlite: real temporary-file modernc SQLite with WAL and migration smoke; no mocks or containers |
| Browser/UI | None | no UI; `typecheck-only`, browser false |
| CI monitor | Yes | `gh`, authenticated with repo scope |

No provisioning required; therefore no SETUP.md. Captain readiness probes every boot/resume: initial commit/clean main; Go >=1.26 (CI exact 1.26.5); git; authenticated `gh`; writable temp dir and Unix sockets. For every DAG with `needsDb=true`, readiness means real temporary-file SQLite through the modernc driver, WAL enabled, and migration smoke passes; never mocks or containers. Before d00 only direct scaffold checks apply. After d00 lands, probe Make targets, CI config, `make verify`, fake socket, and real temp-file SQLite harness.

## DAG-of-DAG overview
| id | description | dependsOn | tolerance | orchestrator | thinking | judge |
|---|---|---|---|---|---|---|
| d00-foundation | make verify | — | standard | worker-model | medium | frontier-model judge, bounded 2× |
| d10-herdr-config-cli | make test-herdr-cli | d00-foundation | low | frontier-model | high | frontier-model judge, bounded 2× |
| d20-state-store | make test-state | d00-foundation | low | frontier-model | high | frontier-model judge, bounded 2× |
| d30-recovery-core | make test-recovery | d10-herdr-config-cli, d20-state-store | low | frontier-model | high | frontier-model judge, bounded 2× |
| d40-adapters-capture | make test-adapters-capture | d10-herdr-config-cli, d20-state-store | low | frontier-model | high | frontier-model judge, bounded 2× |
| d50-runners | make test-runners | d30-recovery-core, d40-adapters-capture | low | frontier-model | high | frontier-model judge, bounded 2× |
| d60-platform-plugin | make test-platform-plugin | d10-herdr-config-cli, d50-runners | low | frontier-model | high | frontier-model judge, bounded 2× |
| d70-release-acceptance | make verify && make acceptance | d50-runners, d60-platform-plugin | low | frontier-model | high | frontier-model judge, bounded 2× |

Runnable iff all dependencies passed and not failed. Recompute after status change. Failure blocks dependents; independent DAGs continue. No runnable/running means stop. Scheduling uses dependencies only.

## Per-DAG summary
### DAG d00-foundation
- Contract: `dags/d00-foundation-contract.md`; L2: `dags/d00-foundation.json`; branch: `fleet/herdr-sheepdog-v1/d00-foundation`
- Routing: standard / sonnet / medium; planned `codex-worker` + `codex-reviewer`
- Tasks: 3; real local SQLite: false; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d10-herdr-config-cli
- Contract: `dags/d10-herdr-config-cli-contract.md`; L2: `dags/d10-herdr-config-cli.json`; branch: `fleet/herdr-sheepdog-v1/d10-herdr-config-cli`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: false; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d20-state-store
- Contract: `dags/d20-state-store-contract.md`; L2: `dags/d20-state-store.json`; branch: `fleet/herdr-sheepdog-v1/d20-state-store`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d30-recovery-core
- Contract: `dags/d30-recovery-core-contract.md`; L2: `dags/d30-recovery-core.json`; branch: `fleet/herdr-sheepdog-v1/d30-recovery-core`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d40-adapters-capture
- Contract: `dags/d40-adapters-capture-contract.md`; L2: `dags/d40-adapters-capture.json`; branch: `fleet/herdr-sheepdog-v1/d40-adapters-capture`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d50-runners
- Contract: `dags/d50-runners-contract.md`; L2: `dags/d50-runners.json`; branch: `fleet/herdr-sheepdog-v1/d50-runners`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d60-platform-plugin
- Contract: `dags/d60-platform-plugin-contract.md`; L2: `dags/d60-platform-plugin.json`; branch: `fleet/herdr-sheepdog-v1/d60-platform-plugin`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

### DAG d70-release-acceptance
- Contract: `dags/d70-release-acceptance-contract.md`; L2: `dags/d70-release-acceptance.json`; branch: `fleet/herdr-sheepdog-v1/d70-release-acceptance`
- Routing: low / opus / high; planned `codex-frontier-worker` + `codex-frontier-reviewer`
- Tasks: 3; real local SQLite: true; browser: false. Judge: frontier-model state-only authority, bounded 2×.

## Captain protocol
Preflight: enforce model, initial committed clean `main`, tools/readiness above, all contracts/states, then create integration branch and per-DAG branches. Baseline before d00 is documentation/JSON validation plus Go/tool probes; baseline after d00 is `make verify`. Dispatch every runnable DAG in parallel. Orchestrator uses its existing L2 on resume. After DAG completion, verify all acceptance results pass; spawn frontier judge with contract+L2 only. On judge `pass`, captain must merge that DAG branch into `fleet/herdr-sheepdog-v1-integration` before marking the DAG passed, unlocking dependents, or dispatching dependents. Safe merge steps: checkout integration branch; verify clean worktree and expected head; `git merge --no-ff <dag-branch>`; if conflicts or integration-check failures occur, do not hand-edit silently—record needs-fix, re-dispatch the DAG/orchestrator with conflict or check output, and leave dependents locked; run that DAG's integration check, or `make verify` when the DAG contract requires whole-repo verification; commit updated L1 state after the successful merge and check; then recompute runnable set. Fail/needs-fix allows one re-dispatch; second judge failure marks failed and blocks dependents. Per-task attempts max two. Fleet does not loop.

Resume handling: on every boot, inspect branch, worktree, merge state (`MERGE_HEAD`), L1 dagStatus, and whether the DAG branch commits are already ancestors of integration. If a merge is in progress or uncertain, stop dispatch, resolve by re-dispatching/marking needs-fix with exact conflict/check context or aborting to the last committed integration state, then rerun the relevant DAG integration check or `make verify` before marking passed. If a DAG is marked passed but its branch is not an ancestor of integration, treat state as inconsistent, merge/check/commit L1 before unlocking anything else.

After all pass: checkout `fleet/herdr-sheepdog-v1-integration`, verify every passed DAG branch is merged, run `make verify` on that integration branch, commit state/handoff, push integration, then offer `gh pr create --base main --head fleet/herdr-sheepdog-v1-integration` for the human to choose; do not execute PR creation automatically. Handoff records outcome, verify, failed DAGs, changes, promoted knowledge, and human merge instruction.

## Resume and knowledge
State files are sole memory and are committed after every task/state transition. Reload L1 `knowledge` (initially empty), contracts, and L2. Skip passed/failed; resume running; dispatch newly runnable. Worker handover is context management, not an attempt. Worker proposals enter `knowledgeDelta`; frontier agents may promote durable rules and append L1 knowledge.

## Escalation
Orchestrator resolves technical ambiguity and records assumptions. Captain receives completion/failure/hard-stop only. Judge authority bounded twice. Unresolvable human-only block sets stop flag, commits state, and stops without spinning.
