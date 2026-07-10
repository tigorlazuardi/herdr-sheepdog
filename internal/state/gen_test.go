package state_test

import (
	"testing"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/model"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/state/gen/table"
)

func TestGeneratedJetMetadataMatchesStateSchema(t *testing.T) {
	if got := table.FailureEpisode.TableName(); got != "failure_episode" {
		t.Fatalf("FailureEpisode table name = %q, want %q", got, "failure_episode")
	}
	if got := table.FailureEpisode.ID.Name(); got != "id" {
		t.Fatalf("FailureEpisode.ID column name = %q, want %q", got, "id")
	}
	if got := table.FailureEpisode.TargetID.Name(); got != "target_id" {
		t.Fatalf("FailureEpisode.TargetID column name = %q, want %q", got, "target_id")
	}
	if got := table.RecoveryLease.RunnerKind.Name(); got != "runner_kind" {
		t.Fatalf("RecoveryLease.RunnerKind column name = %q, want %q", got, "runner_kind")
	}
	if got := table.OneShotOverride.ResumeAt.Name(); got != "resume_at" {
		t.Fatalf("OneShotOverride.ResumeAt column name = %q, want %q", got, "resume_at")
	}

	var episode model.FailureEpisode
	episode.ID = ptr("episode-1")
	episode.TargetID = "target-1"
	episode.SessionID = "default"
	episode.StableTerminalID = "terminal-1"
	episode.PaneID = "pane-1"
	episode.Adapter = "claude"
	episode.Agent = "worker"
	episode.FailureKind = "rate_limit"
	episode.Classification = "rate-limited"
	episode.TimingSource = "retry_policy"
	episode.State = "waiting"
	episode.CreatedAt = "2026-07-09T03:35:00Z"
	episode.UpdatedAt = "2026-07-09T03:35:00Z"
}

func ptr[T any](v T) *T {
	return &v
}
