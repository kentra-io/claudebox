package cmd

import (
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestDestroyCommandExplicitTarget(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0}, // docker rm -f
		},
	}

	exitCode := DestroyCommand(mock, "my-container")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Args[2] != "my-container" {
		t.Fatalf("expected container name 'my-container', got %q", mock.Calls[0].Args[2])
	}
}

func TestDestroyCommandDefaultTarget(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0}, // docker rm -f
		},
	}

	exitCode := DestroyCommand(mock, "")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestDestroyCommandFailure(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 1}, // docker rm -f fails
		},
	}

	exitCode := DestroyCommand(mock, "bad-container")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}
