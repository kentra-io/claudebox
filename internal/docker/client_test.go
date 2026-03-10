package docker

import (
	"testing"
)

func TestMatcherPrecedenceOverSequential(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "sequential"},
		},
		Matchers: []MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: MockResult{Stdout: "matched"}},
		},
	}

	stdout, _, _, _ := mock.Run("docker", "inspect", "-f", "{{.State.Running}}", "foo")
	if stdout != "matched" {
		t.Fatalf("expected matcher to win, got %q", stdout)
	}

	// Non-matching call should fall through to sequential
	stdout, _, _, _ = mock.Run("git", "status")
	if stdout != "sequential" {
		t.Fatalf("expected sequential fallback, got %q", stdout)
	}
}

func TestMatcherTimesExhaustion(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "fallback"},
		},
		Matchers: []MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: MockResult{Stdout: "first"}, Times: 1},
		},
	}

	stdout, _, _, _ := mock.Run("docker", "inspect", "foo")
	if stdout != "first" {
		t.Fatalf("first call should match, got %q", stdout)
	}

	stdout, _, _, _ = mock.Run("docker", "inspect", "foo")
	if stdout != "fallback" {
		t.Fatalf("second call should fall back to sequential, got %q", stdout)
	}
}

func TestMatcherUnlimitedTimes(t *testing.T) {
	mock := &MockCommander{
		Matchers: []MockMatcher{
			{Name: "docker", ArgPat: "ps", Result: MockResult{Stdout: "always"}, Times: 0},
		},
	}

	for i := 0; i < 5; i++ {
		stdout, _, _, _ := mock.Run("docker", "ps")
		if stdout != "always" {
			t.Fatalf("call %d: expected 'always', got %q", i, stdout)
		}
	}
}

func TestMatcherFirstMatchWins(t *testing.T) {
	mock := &MockCommander{
		Matchers: []MockMatcher{
			{Name: "docker", Result: MockResult{Stdout: "broad"}},
			{Name: "docker", ArgPat: "inspect", Result: MockResult{Stdout: "specific"}},
		},
	}

	stdout, _, _, _ := mock.Run("docker", "inspect", "foo")
	if stdout != "broad" {
		t.Fatalf("first matcher should win, got %q", stdout)
	}
}

func TestMatcherNameOnly(t *testing.T) {
	mock := &MockCommander{
		Matchers: []MockMatcher{
			{Name: "git", Result: MockResult{Stdout: "git-match"}},
		},
	}

	stdout, _, _, _ := mock.Run("git", "status")
	if stdout != "git-match" {
		t.Fatalf("expected name-only match, got %q", stdout)
	}

	// Different name should not match
	stdout, _, _, _ = mock.Run("docker", "ps")
	if stdout != "" {
		t.Fatalf("expected empty fallback, got %q", stdout)
	}
}

func TestMatcherArgPatOnly(t *testing.T) {
	mock := &MockCommander{
		Matchers: []MockMatcher{
			{ArgPat: "inspect", Result: MockResult{Stdout: "inspected"}},
		},
	}

	stdout, _, _, _ := mock.Run("docker", "inspect", "foo")
	if stdout != "inspected" {
		t.Fatalf("expected argpat-only match, got %q", stdout)
	}
}

func TestSequentialFallbackWithoutMatchers(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "first"},
			{Stdout: "second"},
		},
	}

	stdout, _, _, _ := mock.Run("a", "b")
	if stdout != "first" {
		t.Fatalf("expected 'first', got %q", stdout)
	}
	stdout, _, _, _ = mock.Run("c", "d")
	if stdout != "second" {
		t.Fatalf("expected 'second', got %q", stdout)
	}
}

func TestCallsRecordedWithMatchers(t *testing.T) {
	mock := &MockCommander{
		Matchers: []MockMatcher{
			{Name: "docker", Result: MockResult{Stdout: "ok"}},
		},
	}

	mock.Run("docker", "ps")
	mock.Run("docker", "inspect", "foo")

	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 recorded calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Args[0] != "ps" {
		t.Fatalf("expected 'ps', got %q", mock.Calls[0].Args[0])
	}
}
