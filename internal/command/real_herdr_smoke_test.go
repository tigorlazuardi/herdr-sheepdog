package command_test

import (
	"os"
	"strings"
	"testing"

	"github.com/tigorlazuardi/herdr-sheepdog/internal/testkit/binharness"
)

const envRealHerdrSocket = "SHEEPDOG_REAL_HERDR_SOCKET"

func TestRealHerdrSmokeCheckNow(t *testing.T) {
	socketPath := os.Getenv(envRealHerdrSocket)
	if socketPath == "" {
		t.Skip(envRealHerdrSocket + " not set; skipping optional real Herdr smoke")
	}

	h := binharness.New(repoRoot(t))
	result := runSheepdog(t, h, map[string]string{"HERDR_SOCKET": socketPath}, "check-now")
	assertExit(t, result, 0)
	if !strings.HasPrefix(result.Stdout, "checked ") || !strings.HasSuffix(result.Stdout, " session(s)\n") {
		t.Fatalf("check-now stdout = %q, want checked session count", result.Stdout)
	}
}
