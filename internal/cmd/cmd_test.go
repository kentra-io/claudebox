package cmd

import (
	"testing"
)

func TestTermEnvArgs(t *testing.T) {
	t.Run("empty when nothing set", func(t *testing.T) {
		getenv := func(string) string { return "" }
		args := termEnvArgs(getenv)
		if len(args) != 0 {
			t.Fatalf("expected empty, got %v", args)
		}
	})

	t.Run("forwards set vars", func(t *testing.T) {
		env := map[string]string{
			"TERM":         "xterm-256color",
			"TERM_PROGRAM": "iTerm2.app",
		}
		getenv := func(key string) string { return env[key] }

		args := termEnvArgs(getenv)
		expected := []string{"-e", "TERM=xterm-256color", "-e", "TERM_PROGRAM=iTerm2.app"}
		if len(args) != len(expected) {
			t.Fatalf("expected %v, got %v", expected, args)
		}
		for i := range expected {
			if args[i] != expected[i] {
				t.Fatalf("args[%d]: expected %q, got %q", i, expected[i], args[i])
			}
		}
	})

	t.Run("forwards all four vars", func(t *testing.T) {
		env := map[string]string{
			"TERM":         "xterm-256color",
			"COLORTERM":    "truecolor",
			"TERM_PROGRAM": "iTerm2.app",
			"LC_TERMINAL":  "iTerm2",
		}
		getenv := func(key string) string { return env[key] }

		args := termEnvArgs(getenv)
		if len(args) != 8 { // 4 vars × 2 ("-e" + "KEY=val")
			t.Fatalf("expected 8 args, got %d: %v", len(args), args)
		}
		// Verify pairs
		pairs := map[string]string{
			"TERM":         "xterm-256color",
			"COLORTERM":    "truecolor",
			"TERM_PROGRAM": "iTerm2.app",
			"LC_TERMINAL":  "iTerm2",
		}
		for i := 0; i < len(args); i += 2 {
			if args[i] != "-e" {
				t.Fatalf("expected -e at index %d, got %q", i, args[i])
			}
		}
		for key, val := range pairs {
			want := key + "=" + val
			found := false
			for _, a := range args {
				if a == want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("missing %s in args: %v", want, args)
			}
		}
	})

	t.Run("defaults to os.Getenv when no arg", func(t *testing.T) {
		t.Setenv("TERM", "test-term")
		t.Setenv("COLORTERM", "")
		t.Setenv("TERM_PROGRAM", "")
		t.Setenv("LC_TERMINAL", "")
		args := termEnvArgs()
		if len(args) != 2 || args[1] != "TERM=test-term" {
			t.Fatalf("expected TERM forwarded, got %v", args)
		}
	})
}
