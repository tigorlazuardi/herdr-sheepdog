package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/fakeherdr"
)

func TestCallUsesOneConnectionPerRequest(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	seen := make([]int64, 0, 2)
	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		mu.Lock()
		seen = append(seen, conn.ID)
		mu.Unlock()

		var req Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		return conn.SendJSON(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"sessions": []map[string]any{{"name": "default"}},
			},
		})
	})

	client := NewClient(server.SocketPath())
	for i := 0; i < 2; i++ {
		var got SessionSnapshot
		if err := client.Call(context.Background(), MethodSessionSnapshot, NewSessionSnapshotParams(nil), &got); err != nil {
			t.Fatalf("Call %d returned error: %v", i, err)
		}
		if len(got.Sessions) != 1 || got.Sessions[0].Name != "default" {
			t.Fatalf("snapshot = %+v, want default session", got)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("connections = %d, want 2", len(seen))
	}
	if seen[0] == seen[1] {
		t.Fatalf("connection IDs = %v, want distinct IDs", seen)
	}
}

func TestDefaultSessionsAreExplicitInParams(t *testing.T) {
	t.Parallel()

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req struct {
			ID     string `json:"id"`
			Params struct {
				Sessions []string `json:"sessions"`
			} `json:"params"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		if !reflect.DeepEqual(req.Params.Sessions, []string{"default"}) {
			return conn.SendJSON(map[string]any{"id": req.ID, "error": map[string]any{"code": 400, "message": "missing explicit default session"}})
		}
		return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []any{}}})
	})

	client := NewClient(server.SocketPath())
	var got SessionSnapshot
	if err := client.Call(context.Background(), MethodSessionSnapshot, NewSessionSnapshotParams(nil), &got); err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
}

func TestSubscriptionStreamsReconnectsAndSnapshotsBeforeResubscribe(t *testing.T) {
	t.Parallel()

	type requestRecord struct {
		method   Method
		sessions []string
	}
	var mu sync.Mutex
	var requests []requestRecord
	var firstSub *fakeherdr.Connection
	var secondSub chan *fakeherdr.Connection
	secondSub = make(chan *fakeherdr.Connection, 1)

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req struct {
			ID     string `json:"id"`
			Method Method `json:"method"`
			Params struct {
				Sessions []string `json:"sessions"`
			} `json:"params"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		mu.Lock()
		requests = append(requests, requestRecord{method: req.Method, sessions: append([]string(nil), req.Params.Sessions...)})
		if req.Method == MethodEventsSubscribe && firstSub == nil {
			firstSub = conn
		} else if req.Method == MethodEventsSubscribe {
			select {
			case secondSub <- conn:
			default:
			}
		}
		mu.Unlock()

		switch req.Method {
		case MethodSessionSnapshot:
			return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default"}}}})
		case MethodEventsSubscribe:
			return conn.SendJSON(map[string]any{"event": "events.subscription_started", "session": "default"})
		default:
			return conn.SendJSON(map[string]any{"id": req.ID, "error": map[string]any{"code": 404, "message": "unknown method"}})
		}
	})

	client := NewClient(server.SocketPath())
	client.Backoff = Backoff{Initial: time.Millisecond, Max: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub := client.Subscribe(ctx, MethodEventsSubscribe, NewSubscribeParams(nil))

	if ev := readEvent(t, sub.Events); ev.Event != EventSubscriptionStarted {
		t.Fatalf("first event = %q, want subscription started", ev.Event)
	}

	deadline := time.After(time.Second)
	for {
		mu.Lock()
		conn := firstSub
		mu.Unlock()
		if conn != nil {
			if err := conn.Close(); err != nil {
				t.Fatalf("Close first subscription returned error: %v", err)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for first subscription connection")
		default:
			time.Sleep(time.Millisecond)
		}
	}

	select {
	case <-secondSub:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for resubscribe")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) < 3 {
		t.Fatalf("requests = %+v, want subscribe, snapshot, subscribe", requests)
	}
	if requests[0].method != MethodEventsSubscribe || requests[1].method != MethodSessionSnapshot || requests[2].method != MethodEventsSubscribe {
		t.Fatalf("request methods = %+v, want subscribe, snapshot, subscribe", requests)
	}
	for _, req := range requests[:3] {
		if !reflect.DeepEqual(req.sessions, []string{"default"}) {
			t.Fatalf("sessions for %s = %v, want [default]", req.method, req.sessions)
		}
	}
}

func TestUnknownEnumInResponseFailsClosed(t *testing.T) {
	t.Parallel()

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"sessions": []map[string]any{{"name": "default", "agents": []map[string]any{{"id": "a1", "pane_id": "p1", "status": "paused"}}}}}})
	})

	client := NewClient(server.SocketPath())
	var got SessionSnapshot
	err := client.Call(context.Background(), MethodSessionSnapshot, NewSessionSnapshotParams(nil), &got)
	if err == nil {
		t.Fatal("Call returned nil error, want unknown enum error")
	}
	if !errors.Is(err, ErrUnknownSafetyEnum) {
		t.Fatalf("error = %v, want ErrUnknownSafetyEnum", err)
	}
	var enumErr *UnknownSafetyEnumError
	if !errors.As(err, &enumErr) {
		t.Fatalf("error = %T, want UnknownSafetyEnumError", err)
	}
	if enumErr.Field != "sessions[0].agents[0].status" || enumErr.Value != "paused" {
		t.Fatalf("enum error = %+v, want status paused", enumErr)
	}
}

func TestAdditiveUnknownFieldsAreTolerated(t *testing.T) {
	t.Parallel()

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		var req Request
		if err := json.Unmarshal(payload, &req); err != nil {
			return err
		}
		return conn.SendJSON(map[string]any{"id": req.ID, "result": map[string]any{"extra": "ignored", "sessions": []map[string]any{{"name": "default", "future": true, "agents": []map[string]any{{"id": "a1", "pane_id": "p1", "status": "working", "new_field": "ignored"}}}}}})
	})

	client := NewClient(server.SocketPath())
	var got SessionSnapshot
	if err := client.Call(context.Background(), MethodSessionSnapshot, NewSessionSnapshotParams(nil), &got); err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if got.Sessions[0].Agents[0].Status != AgentStatusWorking {
		t.Fatalf("status = %q, want working", got.Sessions[0].Agents[0].Status)
	}
}

func TestUnknownEnumInEventFailsClosed(t *testing.T) {
	t.Parallel()

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		return conn.SendJSON(map[string]any{"event": "pane.agent_status_changed", "session": "default", "data": map[string]any{"id": "a1", "pane_id": "p1", "status": "mystery"}})
	})

	client := NewClient(server.SocketPath())
	client.Backoff = Backoff{Initial: time.Hour, Max: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub := client.Subscribe(ctx, MethodEventsSubscribe, NewSubscribeParams(nil))

	err := readError(t, sub.Errors)
	if !errors.Is(err, ErrUnknownSafetyEnum) {
		t.Fatalf("error = %v, want ErrUnknownSafetyEnum", err)
	}
}

func TestMalformedFrameErrorsNotPanics(t *testing.T) {
	t.Parallel()

	server := startFake(t, func(conn *fakeherdr.Connection, payload json.RawMessage) error {
		return conn.SendRaw([]byte("{not-json"))
	})

	client := NewClient(server.SocketPath())
	var got SessionSnapshot
	err := client.Call(context.Background(), MethodSessionSnapshot, NewSessionSnapshotParams(nil), &got)
	if err == nil {
		t.Fatal("Call returned nil error, want malformed frame error")
	}
	if !errors.Is(err, ErrProtocol) {
		t.Fatalf("error = %v, want ErrProtocol", err)
	}
}

func TestSchemaFixtureRoundTripAndOptionalLiveSchema(t *testing.T) {
	t.Parallel()

	payload := readFixture(t)
	var fixture struct {
		Request       Request       `json:"request"`
		Response      responseFrame `json:"response"`
		ErrorResponse responseFrame `json:"error_response"`
		Event         Event         `json:"event"`
		Methods       []Method      `json:"known_methods"`
		Events        []EventName   `json:"known_events"`
		Statuses      []AgentStatus `json:"known_agent_statuses"`
		Assumptions   []string      `json:"assumptions"`
	}
	if err := json.Unmarshal(payload, &fixture); err != nil {
		t.Fatalf("Unmarshal fixture returned error: %v", err)
	}
	for _, assumption := range fixture.Assumptions {
		if strings.Contains(assumption, "no `herdr api schema`") {
			goto foundAssumption
		}
	}
	t.Fatal("fixture missing explicit no live herdr api schema assumption")
foundAssumption:

	roundTripJSON(t, fixture.Request, &Request{})
	roundTripJSON(t, fixture.Response, &responseFrame{})
	roundTripJSON(t, fixture.ErrorResponse, &responseFrame{})
	roundTripJSON(t, fixture.Event, &Event{})
	if err := fixture.Event.Validate(); err != nil {
		t.Fatalf("fixture event Validate returned error: %v", err)
	}
	for _, method := range fixture.Methods {
		if err := method.Validate("method"); err != nil {
			t.Fatalf("fixture method %q failed validation: %v", method, err)
		}
	}
	for _, event := range fixture.Events {
		if err := event.Validate("event"); err != nil {
			t.Fatalf("fixture event %q failed validation: %v", event, err)
		}
	}
	for _, status := range fixture.Statuses {
		if err := status.Validate("status"); err != nil {
			t.Fatalf("fixture status %q failed validation: %v", status, err)
		}
	}

	path, err := exec.LookPath("herdr")
	if err != nil {
		t.Skipf("skipping live schema diff: herdr binary not found: %v", err)
	}
	cmd := exec.Command(path, "api", "schema", "--json")
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("skipping live schema diff: herdr api schema unavailable or failed: %v", err)
	}
	if !json.Valid(out) {
		t.Fatalf("herdr api schema output is not valid JSON: %q", out)
	}
}

func readEvent(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("event channel closed")
		}
		return ev
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
	}
	return Event{}
}

func readError(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err, ok := <-ch:
		if !ok {
			t.Fatal("error channel closed")
		}
		return err
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for error")
	}
	return nil
}

func startFake(t *testing.T, handler fakeherdr.Handler) *fakeherdr.Server {
	t.Helper()
	server, err := fakeherdr.Start(handler)
	if err != nil {
		t.Fatalf("fakeherdr.Start returned error: %v", err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Fatalf("server.Close returned error: %v", err)
		}
	})
	return server
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	payload, err := os.ReadFile("testdata/schema_fixture.json")
	if err != nil {
		t.Fatalf("ReadFile fixture returned error: %v", err)
	}
	return payload
}

func roundTripJSON(t *testing.T, in any, out any) {
	t.Helper()
	payload, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("Marshal(%T) returned error: %v", in, err)
	}
	if err := json.Unmarshal(payload, out); err != nil {
		t.Fatalf("Unmarshal(%T) returned error: %v", out, err)
	}
}
