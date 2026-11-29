package main

import "testing"

func TestValidateMode(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"all", "gateway", "worker"} {
		if err := validateMode(valid); err != nil {
			t.Fatalf("validateMode(%q) unexpected error: %v", valid, err)
		}
	}

	if err := validateMode("invalid"); err == nil {
		t.Fatalf("validateMode(invalid) expected error, got nil")
	}
}
