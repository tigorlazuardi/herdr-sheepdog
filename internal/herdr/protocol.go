package herdr

import (
	"encoding/json"
	"fmt"
)

const DefaultSession = "default"

type Method string

const (
	MethodEventsSubscribe Method = "events.subscribe"
	MethodSessionSnapshot Method = "session.snapshot"
)

func (m Method) Known() bool {
	switch m {
	case MethodEventsSubscribe, MethodSessionSnapshot:
		return true
	default:
		return false
	}
}

func (m Method) Validate(field string) error {
	if m.Known() {
		return nil
	}
	return &UnknownSafetyEnumError{Field: field, Value: string(m)}
}

type AgentStatus string

const (
	AgentStatusWorking AgentStatus = "working"
	AgentStatusBlocked AgentStatus = "blocked"
)

func (s AgentStatus) Known() bool {
	switch s {
	case AgentStatusWorking, AgentStatusBlocked:
		return true
	default:
		return false
	}
}

func (s AgentStatus) Validate(field string) error {
	if s.Known() {
		return nil
	}
	return &UnknownSafetyEnumError{Field: field, Value: string(s)}
}

type Sessions []string

func NormalizeSessions(sessions []string) []string {
	if len(sessions) == 0 {
		return []string{DefaultSession}
	}
	out := make([]string, len(sessions))
	copy(out, sessions)
	return out
}

type Request struct {
	ID     string `json:"id"`
	Method Method `json:"method"`
	Params any    `json:"params,omitempty"`
}

type responseFrame struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type SubscribeParams struct {
	Sessions []string `json:"sessions"`
}

func NewSubscribeParams(sessions []string) SubscribeParams {
	return SubscribeParams{Sessions: NormalizeSessions(sessions)}
}

type SessionSnapshotParams struct {
	Sessions []string `json:"sessions"`
}

func NewSessionSnapshotParams(sessions []string) SessionSnapshotParams {
	return SessionSnapshotParams{Sessions: NormalizeSessions(sessions)}
}

type SessionSnapshot struct {
	Sessions []Session `json:"sessions"`
}

func (s *SessionSnapshot) Validate() error {
	for i := range s.Sessions {
		if err := s.Sessions[i].Validate(fmt.Sprintf("sessions[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

type Session struct {
	Name   string  `json:"name"`
	Agents []Agent `json:"agents,omitempty"`
}

func (s *Session) Validate(prefix string) error {
	for i := range s.Agents {
		if err := s.Agents[i].Validate(fmt.Sprintf("%s.agents[%d]", prefix, i)); err != nil {
			return err
		}
	}
	return nil
}

type Agent struct {
	ID     string      `json:"id"`
	PaneID string      `json:"pane_id"`
	Status AgentStatus `json:"status"`
}

func (a *Agent) Validate(prefix string) error {
	return a.Status.Validate(prefix + ".status")
}

type EventName string

const (
	EventSessionSnapshot     EventName = "session.snapshot"
	EventPaneAgentStatus     EventName = "pane.agent_status_changed"
	EventPaneAgentDetected   EventName = "pane.agent_detected"
	EventPaneCreated         EventName = "pane.created"
	EventPaneMoved           EventName = "pane.moved"
	EventSubscriptionStarted EventName = "events.subscription_started"
)

func (e EventName) Known() bool {
	switch e {
	case EventSessionSnapshot, EventPaneAgentStatus, EventPaneAgentDetected, EventPaneCreated, EventPaneMoved, EventSubscriptionStarted:
		return true
	default:
		return false
	}
}

func (e EventName) Validate(field string) error {
	if e.Known() {
		return nil
	}
	return &UnknownSafetyEnumError{Field: field, Value: string(e)}
}

type Event struct {
	Event   EventName       `json:"event"`
	Session string          `json:"session,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Event) Validate() error {
	if err := e.Event.Validate("event"); err != nil {
		return err
	}
	switch e.Event {
	case EventSessionSnapshot:
		if len(e.Data) == 0 {
			return nil
		}
		var snapshot SessionSnapshot
		if err := json.Unmarshal(e.Data, &snapshot); err != nil {
			return fmt.Errorf("decode session snapshot event: %w", err)
		}
		if err := snapshot.Validate(); err != nil {
			return err
		}
	case EventPaneAgentStatus, EventPaneAgentDetected:
		if len(e.Data) == 0 {
			return nil
		}
		var agent Agent
		if err := json.Unmarshal(e.Data, &agent); err != nil {
			return fmt.Errorf("decode agent event: %w", err)
		}
		if err := agent.Validate("data"); err != nil {
			return err
		}
	}
	return nil
}
