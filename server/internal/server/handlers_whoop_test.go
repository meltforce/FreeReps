package server

import "testing"

// TestWhoopStateLength catches a state of another length, which WHOOP refuses
// at the start of the authorization, and one that repeats.
func TestWhoopStateLength(t *testing.T) {
	a, b := newWhoopState(), newWhoopState()
	if len(a) != 8 {
		t.Errorf("state %q has %d characters, want 8", a, len(a))
	}
	if a == b {
		t.Errorf("two states are both %q", a)
	}
}
