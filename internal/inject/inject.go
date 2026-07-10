// Package inject sends adapter-owned resume key sequences to supported Herdr panes.
package inject

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/adapter"
	"github.com/tigorlazuardi/herdr-sheepdog/internal/herdr"
)

const (
	controlCValue = "ctrl+c"
	enterValue    = "enter"
)

const (
	// ClaudeSequencePause gives Claude Code's TUI time to process interrupt, text, and submit events.
	ClaudeSequencePause = 150 * time.Millisecond
	// CodexSequencePause gives Codex CLI's TUI time to process interrupt, text, and submit events.
	CodexSequencePause = 150 * time.Millisecond
)

// ErrObserveOnly means the requested agent has no tested adapter and must not receive input.
var ErrObserveOnly = errors.New("observe-only agent cannot receive injected input")

// Sender is the minimal Herdr RPC surface required to send key events.
type Sender interface {
	Call(ctx context.Context, method herdr.Method, params any, result any) error
}

// Step is one resume key event plus the pause to wait after sending it.
type Step struct {
	Event herdr.KeyEvent
	Pause time.Duration
}

// ClaudeResumeSequence returns Claude Code's adapter-owned resume key sequence.
func ClaudeResumeSequence(text string) []Step {
	return resumeSequence(text, ClaudeSequencePause)
}

// CodexResumeSequence returns Codex CLI's adapter-owned resume key sequence.
func CodexResumeSequence(text string) []Step {
	return resumeSequence(text, CodexSequencePause)
}

// ResumeSequenceForAgent returns the adapter-owned resume sequence for a supported agent name.
func ResumeSequenceForAgent(agentName, text string) ([]Step, bool) {
	ad, ok := adapter.Lookup(agentName)
	if !ok {
		return nil, false
	}
	switch ad.Name() {
	case "claude":
		return ClaudeResumeSequence(text), true
	case "codex":
		return CodexResumeSequence(text), true
	default:
		return nil, false
	}
}

func resumeSequence(text string, pause time.Duration) []Step {
	return []Step{
		{Event: herdr.KeyEvent{Kind: herdr.KeyEventKindControl, Value: controlCValue}, Pause: pause},
		{Event: herdr.KeyEvent{Kind: herdr.KeyEventKindText, Value: text}, Pause: pause},
		{Event: herdr.KeyEvent{Kind: herdr.KeyEventKindSpecial, Value: enterValue}, Pause: pause},
	}
}

// Injector sends resume key sequences through Herdr after enforcing adapter support.
type Injector struct {
	sender Sender
	sleep  func(context.Context, time.Duration) error
}

// NewInjector constructs an Injector that sends through sender.
func NewInjector(sender Sender) *Injector {
	return &Injector{sender: sender, sleep: sleepContext}
}

// Resume sends steps to paneID if agentName resolves to a supported adapter.
func (i *Injector) Resume(ctx context.Context, agentName string, paneID string, steps []Step) error {
	if i == nil || i.sender == nil {
		return fmt.Errorf("injector sender is required")
	}
	if _, ok := adapter.Lookup(agentName); !ok {
		return fmt.Errorf("%w: %s", ErrObserveOnly, agentName)
	}
	if paneID == "" {
		return fmt.Errorf("pane_id is required")
	}
	for idx, step := range steps {
		if err := step.Event.Validate(fmt.Sprintf("steps[%d].event", idx)); err != nil {
			return err
		}
		params := herdr.NewPaneSendKeysParams(paneID, []herdr.KeyEvent{step.Event})
		if err := i.sender.Call(ctx, herdr.MethodPaneSendKeys, params, nil); err != nil {
			return fmt.Errorf("send resume step %d: %w", idx, err)
		}
		if step.Pause > 0 {
			sleep := i.sleep
			if sleep == nil {
				sleep = sleepContext
			}
			if err := sleep(ctx, step.Pause); err != nil {
				return fmt.Errorf("pause after resume step %d: %w", idx, err)
			}
		}
	}
	return nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
