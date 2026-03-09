package cmd

import (
	"testing"

	"github.com/swarmhq/claudebox/internal/docker"
)

func TestListCommandEmpty(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "", ExitCode: 0},
		},
	}

	exitCode := ListCommand(mock)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestListCommandWithContainers(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/foo\tmain\n", ExitCode: 0},
		},
	}

	exitCode := ListCommand(mock)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}
