package plugin

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestLoadEmbeddedSucceeds(t *testing.T) {
	m, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded error = %v", err)
	}
	if err := Validate(m); err != nil {
		t.Fatalf("Validate embedded manifest error = %v", err)
	}
}

func TestParseRejectsInvalidJSON(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "malformed JSON", input: `{"schema_version":`},
		{name: "unknown top-level field", input: `{"schema_version":1,"name":"sheepdog","version":"0.1.0","hooks":[],"actions":[],"unknown":true}`},
		{name: "unknown hook field", input: `{"schema_version":1,"name":"sheepdog","version":"0.1.0","hooks":[{"event":"pane.created","command":["sheepdog","check-now"],"unknown":true}],"actions":[]}`},
		{name: "unknown action field", input: `{"schema_version":1,"name":"sheepdog","version":"0.1.0","hooks":[],"actions":[{"name":"status","command":["sheepdog","status"],"unknown":true}]}`},
		{name: "trailing content", input: `{"schema_version":1,"name":"sheepdog","version":"0.1.0","hooks":[],"actions":[]} {}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.input))
			if !errors.Is(err, ErrInvalidManifest) {
				t.Fatalf("Parse error = %v, want ErrInvalidManifest", err)
			}
		})
	}
}

func TestValidateAcceptsMinimalManifest(t *testing.T) {
	if err := Validate(minimalManifest()); err != nil {
		t.Fatalf("Validate minimal manifest error = %v", err)
	}
}

func TestValidateRejectsInvalidManifest(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Manifest)
		want   string
	}{
		{name: "wrong schema version", mutate: func(m *Manifest) { m.SchemaVersion = 2 }, want: "schema_version"},
		{name: "wrong name", mutate: func(m *Manifest) { m.Name = "other" }, want: "name"},
		{name: "invalid semver 1.0", mutate: func(m *Manifest) { m.Version = "1.0" }, want: "strict SemVer"},
		{name: "invalid semver v1.0.0", mutate: func(m *Manifest) { m.Version = "v1.0.0" }, want: "strict SemVer"},
		{name: "invalid semver 1.0.0.0", mutate: func(m *Manifest) { m.Version = "1.0.0.0" }, want: "strict SemVer"},
		{name: "invalid semver empty", mutate: func(m *Manifest) { m.Version = "" }, want: "strict SemVer"},
		{name: "zero hooks", mutate: func(m *Manifest) { m.Hooks = nil }, want: "hooks must not be empty"},
		{name: "unknown hook event", mutate: func(m *Manifest) { m.Hooks[0].Event = "pane.deleted" }, want: "not allowed"},
		{name: "duplicate hook event", mutate: func(m *Manifest) {
			m.Hooks = append(m.Hooks, Hook{Event: m.Hooks[0].Event, Command: []string{"sheepdog", "check-now"}})
		}, want: "duplicate hook event"},
		{name: "zero actions", mutate: func(m *Manifest) { m.Actions = nil }, want: "actions must not be empty"},
		{name: "unknown action name", mutate: func(m *Manifest) { m.Actions[0].Name = "shell" }, want: "not allowed"},
		{name: "duplicate action name", mutate: func(m *Manifest) {
			m.Actions = append(m.Actions, Action{Name: m.Actions[0].Name, Command: []string{"sheepdog", "status"}})
		}, want: "duplicate action name"},
		{name: "empty command", mutate: func(m *Manifest) { m.Actions[0].Command = nil }, want: "must not be empty"},
		{name: "command binary not sheepdog", mutate: func(m *Manifest) { m.Actions[0].Command[0] = "/bin/sheepdog" }, want: "command[0]"},
		{name: "empty argv element", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", ""} }, want: "must not be empty"},
		{name: "semicolon metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "status;"} }, want: "metacharacter"},
		{name: "pipe metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "status|cat"} }, want: "metacharacter"},
		{name: "ampersand metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "status&"} }, want: "metacharacter"},
		{name: "dollar paren metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "$(status)"} }, want: "metacharacter"},
		{name: "backtick metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "`status`"} }, want: "metacharacter"},
		{name: "less-than metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "<in"} }, want: "metacharacter"},
		{name: "greater-than metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", ">out"} }, want: "metacharacter"},
		{name: "newline metacharacter", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "status\n"} }, want: "metacharacter"},
		{name: "open brace placeholder", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "{event}"} }, want: "placeholder"},
		{name: "close brace placeholder", mutate: func(m *Manifest) { m.Actions[0].Command = []string{"sheepdog", "event}"} }, want: "placeholder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := minimalManifest()
			tt.mutate(&m)
			err := Validate(m)
			if !errors.Is(err, ErrInvalidManifest) {
				t.Fatalf("Validate error = %v, want ErrInvalidManifest", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate error = %q, want substring %q", err.Error(), tt.want)
			}
		})
	}
}

func TestValidateAgainstBinary(t *testing.T) {
	m := minimalManifest()
	m.Version = "0.1.0"
	if err := ValidateAgainstBinary(m, "dev"); err != nil {
		t.Fatalf("ValidateAgainstBinary dev error = %v", err)
	}
	if err := ValidateAgainstBinary(m, "0.1.0"); err != nil {
		t.Fatalf("ValidateAgainstBinary matching error = %v", err)
	}
	err := ValidateAgainstBinary(m, "0.2.0")
	if !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("ValidateAgainstBinary mismatch error = %v, want ErrInvalidManifest", err)
	}
	for _, want := range []string{"0.1.0", "0.2.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ValidateAgainstBinary mismatch error = %q, want version %q", err.Error(), want)
		}
	}
}

func TestEmbeddedManifestVersionIsStrictSemVer(t *testing.T) {
	m, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded error = %v", err)
	}
	if m.Version != "0.1.0" {
		t.Fatalf("embedded Version = %q, want 0.1.0", m.Version)
	}
	if !semverPattern.MatchString(m.Version) {
		t.Fatalf("embedded Version = %q, want strict SemVer", m.Version)
	}
}

func TestMarshalRoundTripStable(t *testing.T) {
	m := minimalManifest()
	b, err := Marshal(m)
	if err != nil {
		t.Fatalf("Marshal error = %v", err)
	}
	parsed, err := Parse(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("Parse marshaled manifest error = %v", err)
	}
	if err := Validate(parsed); err != nil {
		t.Fatalf("Validate marshaled manifest error = %v", err)
	}
	again, err := Marshal(parsed)
	if err != nil {
		t.Fatalf("Marshal parsed manifest error = %v", err)
	}
	if !bytes.Equal(b, again) {
		t.Fatalf("Marshal roundtrip unstable:\nfirst: %s\nsecond: %s", b, again)
	}
}

func minimalManifest() Manifest {
	return Manifest{
		SchemaVersion: SchemaVersion,
		Name:          "sheepdog",
		Version:       "1.2.3",
		Hooks: []Hook{
			{Event: "pane.created", Command: []string{"sheepdog", "check-now"}},
		},
		Actions: []Action{
			{Name: "status", Command: []string{"sheepdog", "status"}},
		},
	}
}
