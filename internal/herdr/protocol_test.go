package herdr

import (
	"errors"
	"testing"
)

func TestPaneSendKeysMethodIsKnown(t *testing.T) {
	if !MethodPaneSendKeys.Known() {
		t.Fatal("MethodPaneSendKeys.Known() = false, want true")
	}
	if err := MethodPaneSendKeys.Validate("method"); err != nil {
		t.Fatalf("MethodPaneSendKeys.Validate returned error: %v", err)
	}
}

func TestKeyEventKindFailsClosed(t *testing.T) {
	if !KeyEventKindControl.Known() || !KeyEventKindText.Known() || !KeyEventKindSpecial.Known() {
		t.Fatal("known key event kind reported unknown")
	}
	err := KeyEventKind("paste").Validate("kind")
	if !errors.Is(err, ErrUnknownSafetyEnum) {
		t.Fatalf("Validate error = %v, want ErrUnknownSafetyEnum", err)
	}
}

func TestPaneSendKeysParamsValidateRejectsTextNewline(t *testing.T) {
	params := NewPaneSendKeysParams("pane-1", []KeyEvent{{Kind: KeyEventKindText, Value: "continue\n"}})
	if err := params.Validate(); err == nil {
		t.Fatal("Validate returned nil, want newline rejection")
	}
}
