package inject

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
)

type callRecord struct {
	method herdr.Method
	params any
}

type spySender struct {
	calls []callRecord
}

func (s *spySender) Call(_ context.Context, method herdr.Method, params any, _ any) error {
	s.calls = append(s.calls, callRecord{method: method, params: params})
	return nil
}

func TestResumeSequencesNeverEmbedNewlineSubmit(t *testing.T) {
	builders := map[string]func(string) []Step{
		"claude": ClaudeResumeSequence,
		"codex":  CodexResumeSequence,
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			steps := build("continue")
			if len(steps) != 3 {
				t.Fatalf("len(steps) = %d, want 3", len(steps))
			}
			if steps[len(steps)-1].Event.Kind != herdr.KeyEventKindSpecial || steps[len(steps)-1].Event.Value != enterValue {
				t.Fatalf("last event = %#v, want discrete Enter special event", steps[len(steps)-1].Event)
			}
			for i, step := range steps {
				if step.Pause <= 0 {
					t.Fatalf("step %d pause = %v, want non-zero", i, step.Pause)
				}
				if step.Event.Kind == herdr.KeyEventKindText && strings.Contains(step.Event.Value, "\n") {
					t.Fatalf("step %d text value contains newline: %#v", i, step.Event)
				}
				if step.Event.Kind == herdr.KeyEventKindText && strings.Contains(step.Event.Value, "\r") {
					t.Fatalf("step %d text value contains carriage return: %#v", i, step.Event)
				}
			}
		})
	}
}

func TestResumeRejectsObserveOnlyWithoutCallingSender(t *testing.T) {
	sender := &spySender{}
	injector := NewInjector(sender)
	injector.sleep = func(context.Context, time.Duration) error {
		t.Fatal("sleep called for observe-only agent")
		return nil
	}

	err := injector.Resume(context.Background(), "gemini", "pane-1", ClaudeResumeSequence("continue"))
	if !errors.Is(err, ErrObserveOnly) {
		t.Fatalf("Resume error = %v, want ErrObserveOnly", err)
	}
	if len(sender.calls) != 0 {
		t.Fatalf("call count = %d, want 0", len(sender.calls))
	}
}

func TestResumeSendsSupportedAgentStepsInOrder(t *testing.T) {
	sender := &spySender{}
	injector := NewInjector(sender)
	var slept []time.Duration
	injector.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	steps := ClaudeResumeSequence("continue")

	if err := injector.Resume(context.Background(), "claude", "pane-1", steps); err != nil {
		t.Fatalf("Resume returned error: %v", err)
	}
	if len(sender.calls) != len(steps) {
		t.Fatalf("call count = %d, want %d", len(sender.calls), len(steps))
	}
	for i, call := range sender.calls {
		if call.method != herdr.MethodPaneSendKeys {
			t.Fatalf("call %d method = %q, want %q", i, call.method, herdr.MethodPaneSendKeys)
		}
		params, ok := call.params.(herdr.PaneSendKeysParams)
		if !ok {
			t.Fatalf("call %d params = %T, want PaneSendKeysParams", i, call.params)
		}
		if params.PaneID != "pane-1" {
			t.Fatalf("call %d pane_id = %q, want pane-1", i, params.PaneID)
		}
		want := []herdr.KeyEvent{steps[i].Event}
		if !reflect.DeepEqual(params.Events, want) {
			t.Fatalf("call %d events = %#v, want %#v", i, params.Events, want)
		}
	}
	wantSleeps := []time.Duration{ClaudeSequencePause, ClaudeSequencePause, ClaudeSequencePause}
	if !reflect.DeepEqual(slept, wantSleeps) {
		t.Fatalf("slept = %v, want %v", slept, wantSleeps)
	}
}

func TestResumeSequenceForAgentUsesAdapterRegistry(t *testing.T) {
	if _, ok := ResumeSequenceForAgent("unknown", "continue"); ok {
		t.Fatal("unknown agent resolved to resume sequence, want observe-only")
	}
	steps, ok := ResumeSequenceForAgent("codex", "continue")
	if !ok {
		t.Fatal("codex did not resolve to resume sequence")
	}
	if len(steps) != 3 || steps[0].Event.Value != controlCValue || steps[2].Event.Value != enterValue {
		t.Fatalf("codex sequence = %#v, want Ctrl+C/text/Enter", steps)
	}
}
