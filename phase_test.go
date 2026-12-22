package kernel

import "testing"

func TestPhase(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"construct", "validate_graph", "instantiate", "start", "ready", "drain", "stop"} {
		phase, err := ParsePhase(name)
		if err != nil {
			t.Fatalf("ParsePhase(%q): %v", name, err)
		}
		if phase.String() != name {
			t.Errorf("String: got %q, want %q", phase.String(), name)
		}
	}
	if _, err := ParsePhase("boot"); err == nil {
		t.Error("ParsePhase(boot): got nil, want an error")
	}
	if Stop <= Construct {
		t.Error("phase order: stop must come after construct")
	}
}
