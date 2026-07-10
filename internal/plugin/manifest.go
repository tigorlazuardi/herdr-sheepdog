package plugin

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const SchemaVersion = 1

var ErrInvalidManifest = errors.New("invalid plugin manifest")

var semverPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z-.]+)?(\+[0-9A-Za-z-.]+)?$`)

//go:embed manifest.json
var manifestFS embed.FS

type Manifest struct {
	SchemaVersion int      `json:"schema_version"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Hooks         []Hook   `json:"hooks"`
	Actions       []Action `json:"actions"`
}

type Hook struct {
	Event   string   `json:"event"`
	Command []string `json:"command"`
}

type Action struct {
	Name    string   `json:"name"`
	Command []string `json:"command"`
}

func Parse(r io.Reader) (Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%w: decode JSON: %v", ErrInvalidManifest, err)
	}
	if dec.More() {
		return Manifest{}, fmt.Errorf("%w: trailing content after JSON document", ErrInvalidManifest)
	}
	var trailing struct{}
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return Manifest{}, fmt.Errorf("%w: trailing content after JSON document", ErrInvalidManifest)
		}
		return Manifest{}, fmt.Errorf("%w: trailing content after JSON document: %v", ErrInvalidManifest, err)
	}
	return m, nil
}

func Validate(m Manifest) error {
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schema_version = %d, want %d", ErrInvalidManifest, m.SchemaVersion, SchemaVersion)
	}
	if m.Name != "sheepdog" {
		return fmt.Errorf("%w: name = %q, want %q", ErrInvalidManifest, m.Name, "sheepdog")
	}
	if !semverPattern.MatchString(m.Version) {
		return fmt.Errorf("%w: version %q is not strict SemVer", ErrInvalidManifest, m.Version)
	}
	if len(m.Hooks) == 0 {
		return fmt.Errorf("%w: hooks must not be empty", ErrInvalidManifest)
	}
	seenHooks := map[string]bool{}
	for i, hook := range m.Hooks {
		if !allowedHookEvents[hook.Event] {
			return fmt.Errorf("%w: hooks[%d].event %q is not allowed", ErrInvalidManifest, i, hook.Event)
		}
		if seenHooks[hook.Event] {
			return fmt.Errorf("%w: duplicate hook event %q", ErrInvalidManifest, hook.Event)
		}
		seenHooks[hook.Event] = true
		if err := validateCommand(hook.Command); err != nil {
			return fmt.Errorf("%w: hooks[%d].command: %v", ErrInvalidManifest, i, err)
		}
	}
	if len(m.Actions) == 0 {
		return fmt.Errorf("%w: actions must not be empty", ErrInvalidManifest)
	}
	seenActions := map[string]bool{}
	for i, action := range m.Actions {
		if !allowedActionNames[action.Name] {
			return fmt.Errorf("%w: actions[%d].name %q is not allowed", ErrInvalidManifest, i, action.Name)
		}
		if seenActions[action.Name] {
			return fmt.Errorf("%w: duplicate action name %q", ErrInvalidManifest, action.Name)
		}
		seenActions[action.Name] = true
		if err := validateCommand(action.Command); err != nil {
			return fmt.Errorf("%w: actions[%d].command: %v", ErrInvalidManifest, i, err)
		}
	}
	return nil
}

// ValidateAgainstBinary validates the manifest contract against a binary version.
// The development-build sentinel "dev" bypasses exact version matching because
// internal/version.Version intentionally defaults to "dev" until release ldflags
// injection exists; release builds must inject and match the manifest SemVer.
func ValidateAgainstBinary(m Manifest, binaryVersion string) error {
	if err := Validate(m); err != nil {
		return err
	}
	if binaryVersion == "dev" {
		return nil
	}
	if m.Version != binaryVersion {
		return fmt.Errorf("%w: manifest version %q does not match binary version %q", ErrInvalidManifest, m.Version, binaryVersion)
	}
	return nil
}

func Marshal(m Manifest) ([]byte, error) {
	return json.MarshalIndent(m, "", "  ")
}

func Embedded() []byte {
	b, err := manifestFS.ReadFile("manifest.json")
	if err != nil {
		panic(err)
	}
	return bytes.Clone(b)
}

func LoadEmbedded() (Manifest, error) {
	m, err := Parse(bytes.NewReader(Embedded()))
	if err != nil {
		return Manifest{}, err
	}
	if err := Validate(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validateCommand(cmd []string) error {
	if len(cmd) == 0 {
		return errors.New("command must not be empty")
	}
	if cmd[0] != "sheepdog" {
		return fmt.Errorf("command[0] = %q, want %q", cmd[0], "sheepdog")
	}
	for i, arg := range cmd {
		if arg == "" {
			return fmt.Errorf("command[%d] must not be empty", i)
		}
		if strings.ContainsAny(arg, ";&|$`<>\n\r") {
			return fmt.Errorf("command[%d] contains shell metacharacter", i)
		}
		if strings.ContainsAny(arg, "{}") {
			return fmt.Errorf("command[%d] contains template placeholder delimiter", i)
		}
	}
	return nil
}

var allowedHookEvents = map[string]bool{
	"pane.agent_status_changed": true,
	"pane.agent_detected":       true,
	"pane.created":              true,
	"pane.moved":                true,
}

var allowedActionNames = map[string]bool{
	"scheduler-setup":  true,
	"scheduler-status": true,
	"scheduler-remove": true,
	"scheduler-update": true,
	"daemon-start":     true,
	"daemon-status":    true,
	"daemon-stop":      true,
	"config-defaults":  true,
	"config-explain":   true,
	"config-validate":  true,
	"status":           true,
	"check-now":        true,
	"resume-at":        true,
	"resume-after":     true,
	"acknowledge":      true,
	"capture":          true,
}
