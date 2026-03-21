package cmd

import (
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestLoginCommandProvisionExisting(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"test-token-123"}}`
	authStatusJSON := `{"loggedIn":true}`

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: authStatusJSON, ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestLoginCommandNotRunning(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestLoginCommandTriggersInteractiveLogin(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"fresh-token"}}`

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// First auth status check → not logged in
			{Name: "claude", ArgPat: "auth status", Times: 1, Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
			// RunInteractive: claude auth login → success
			{Name: "claude", ArgPat: "auth login", Times: 1, Result: docker.MockResult{ExitCode: 0}},
			// Second auth status check → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":true}`, ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestLoginCommandAuthLoginFails(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
			// RunInteractive: claude auth login → failure
			{Name: "claude", ArgPat: "auth login", Result: docker.MockResult{ExitCode: 1}},
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestLoginCommandPostLoginStillInvalid(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// Both auth status checks return false
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
			// RunInteractive: claude auth login → "succeeds" (exit 0)
			{Name: "claude", ArgPat: "auth login", Result: docker.MockResult{ExitCode: 0}},
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestLoginCommandProvisionFails(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":true}`, ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 1}, // security find-generic-password fails
		},
	}

	exitCode := LoginCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}
