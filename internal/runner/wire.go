package runner

import "github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"

// PluginEvent is the local additive Herdr hook event shape consumed by runners.
// It intentionally includes detection_text without changing shared herdr structs.
type PluginEvent struct {
	Event string          `json:"event"`
	Data  PluginEventData `json:"data"`
}

type PluginEventData struct {
	PaneID        string `json:"pane_id"`
	WorkspaceID   string `json:"workspace_id"`
	Agent         string `json:"agent"`
	AgentID       string `json:"id"`
	AgentStatus   string `json:"agent_status"`
	DetectionText string `json:"detection_text"`
}

// SessionSnapshot is the local additive session.snapshot result shape consumed
// by runners. It allows reading detection_text without modifying internal/herdr.
type SessionSnapshot struct {
	Sessions []SnapshotSession `json:"sessions"`
}

type SnapshotSession struct {
	Name   string          `json:"name"`
	Agents []SnapshotAgent `json:"agents,omitempty"`
}

type SnapshotAgent struct {
	ID            string            `json:"id"`
	Agent         string            `json:"agent"`
	PaneID        string            `json:"pane_id"`
	Status        herdr.AgentStatus `json:"status"`
	DetectionText string            `json:"detection_text"`
}
