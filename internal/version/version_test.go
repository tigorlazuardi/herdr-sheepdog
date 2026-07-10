package version

import "testing"

func TestValid(t *testing.T) {
	t.Run("accepts configured version", func(t *testing.T) {
		if !Valid(Version) {
			t.Fatalf("Valid(%q) = false, want true", Version)
		}
	})

	t.Run("rejects empty version", func(t *testing.T) {
		if Valid("") {
			t.Fatal("Valid(\"\") = true, want false")
		}
	})
}
