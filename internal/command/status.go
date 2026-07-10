package command

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/version"
)

const StatusSchemaVersion = 1

type StatusShell struct {
	SchemaVersion          int                     `json:"schema_version"`
	Version                string                  `json:"version"`
	ActiveEpisodes         int                     `json:"active_episodes"`
	OverdueEpisodes        int                     `json:"overdue_episodes"`
	NeedsAttention         int                     `json:"needs_attention"`
	ActiveByAgent          map[string]int          `json:"active_by_agent"`
	ActiveByFailureKind    map[string]int          `json:"active_by_failure_kind"`
	ActiveByState          map[string]int          `json:"active_by_state"`
	AttemptCounts          map[string]int          `json:"attempt_counts"`
	OutcomeCounts          map[string]int          `json:"outcome_counts"`
	OperationLatencyMillis OperationLatencySummary `json:"operation_latency_millis"`
}

type OperationLatencySummary struct {
	Count int `json:"count"`
	Min   int `json:"min"`
	P50   int `json:"p50"`
	P95   int `json:"p95"`
	Max   int `json:"max"`
}

func CurrentStatusShell() StatusShell {
	return StatusShell{
		SchemaVersion:          StatusSchemaVersion,
		Version:                version.Version,
		ActiveByAgent:          map[string]int{},
		ActiveByFailureKind:    map[string]int{},
		ActiveByState:          map[string]int{},
		AttemptCounts:          map[string]int{},
		OutcomeCounts:          map[string]int{},
		OperationLatencyMillis: OperationLatencySummary{},
	}
}

func WriteStatusJSON(w io.Writer, status StatusShell) error {
	enc := json.NewEncoder(w)
	return enc.Encode(status)
}

func WriteStatusHuman(w io.Writer, status StatusShell) error {
	if status.ActiveEpisodes == 0 && status.NeedsAttention == 0 {
		_, err := fmt.Fprintln(w, "No active Failure Episodes.")
		return err
	}
	_, err := fmt.Fprintf(w, "Active Failure Episodes: %d\nNeeds Attention: %d\n", status.ActiveEpisodes, status.NeedsAttention)
	return err
}
