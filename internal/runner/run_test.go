package runner

import "testing"

func TestOutputAndEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	if _, err := Run(t.Context(), t.TempDir(), nil, 3, "/bin/sh", "-c", "echo oversized"); err == nil {
		t.Fatal("unbounded output")
	}
	if result, err := Run(t.Context(), t.TempDir(), nil, 8, "/bin/sh", "-c", "printf %s \"$OPENAI_API_KEY\""); err != nil || len(result) != 0 {
		t.Fatalf("unexpected %q or %v", result, err)
	}
}
