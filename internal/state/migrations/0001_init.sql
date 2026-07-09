-- +goose Up
-- Sheepdog stores all wall-clock timestamps as UTC RFC3339 text (for example,
-- 2026-07-09T03:35:00Z). This keeps due-time behavior deterministic across
-- restarts, sleep/offline periods, and SQLite tooling without preserving screen
-- or prompt content in recovery state.

CREATE TABLE recovery_lease (
    target_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL DEFAULT 'default',
    stable_terminal_id TEXT NOT NULL,
    pane_id TEXT NOT NULL,
    holder_id TEXT NOT NULL,
    runner_kind TEXT NOT NULL CHECK (runner_kind IN ('hook_worker', 'reconcile_run', 'daemon')),
    acquired_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK (length(target_id) > 0),
    CHECK (length(stable_terminal_id) > 0),
    CHECK (length(pane_id) > 0),
    CHECK (length(holder_id) > 0)
);

CREATE INDEX recovery_lease_expires_at_idx ON recovery_lease (expires_at);
CREATE INDEX recovery_lease_session_target_idx ON recovery_lease (session_id, stable_terminal_id);

CREATE TABLE failure_episode (
    id TEXT PRIMARY KEY,
    target_id TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT 'default',
    stable_terminal_id TEXT NOT NULL,
    pane_id TEXT NOT NULL,
    adapter TEXT NOT NULL,
    agent TEXT NOT NULL,
    failure_kind TEXT NOT NULL CHECK (failure_kind IN ('rate_limit', 'transient')),
    classification TEXT NOT NULL,
    timing_source TEXT NOT NULL CHECK (timing_source IN ('parsed_reset', 'retry_policy', 'one_shot_override', 'immediate')),
    state TEXT NOT NULL CHECK (state IN ('waiting', 'due', 'attempting', 'confirming', 'confirmed', 'needs_attention', 'acknowledged', 'superseded', 'cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    due_at TEXT,
    last_attempt_at TEXT,
    confirmation_deadline_at TEXT,
    last_outcome TEXT,
    notified_at TEXT,
    acknowledged_at TEXT,
    superseded_at TEXT,
    completed_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK (length(id) > 0),
    CHECK (length(target_id) > 0),
    CHECK (length(stable_terminal_id) > 0),
    CHECK (length(pane_id) > 0),
    CHECK (length(adapter) > 0),
    CHECK (length(agent) > 0),
    CHECK (length(classification) > 0)
);

CREATE INDEX failure_episode_active_target_idx ON failure_episode (target_id, state, due_at);
CREATE INDEX failure_episode_state_due_idx ON failure_episode (state, due_at);
CREATE INDEX failure_episode_retention_idx ON failure_episode (completed_at, updated_at);
CREATE INDEX failure_episode_notification_idx ON failure_episode (state, notified_at);

CREATE TABLE one_shot_override (
    id TEXT PRIMARY KEY,
    episode_id TEXT NOT NULL,
    resume_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    consumed_at TEXT,
    FOREIGN KEY (episode_id) REFERENCES failure_episode (id) ON DELETE CASCADE,
    CHECK (length(id) > 0),
    CHECK (length(episode_id) > 0)
);

CREATE INDEX one_shot_override_episode_idx ON one_shot_override (episode_id, created_at);
CREATE INDEX one_shot_override_resume_at_idx ON one_shot_override (resume_at);
