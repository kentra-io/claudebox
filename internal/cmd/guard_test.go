package cmd

import (
	"strings"
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestGuardCommandNoContainers(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "", ExitCode: 0}, // docker ps (no containers)
		},
	}

	exitCode := GuardCommand(mock, false, strings.NewReader(""))
	if exitCode != 0 {
		t.Fatalf("expected exit 0 with no containers, got %d", exitCode)
	}
}

func TestGuardCommandActiveSessionUserDeclines(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			// docker ps — one running container
			{Stdout: "claudebox-abc\tUp 5m\t/home/user/project\tmain\n", ExitCode: 0},
			// docker top — claude process visible
			{Stdout: "UID  PID  CMD\n1000 42 claude --dangerously-skip-permissions\n", ExitCode: 0},
		},
	}

	// User sends "n" (decline)
	exitCode := GuardCommand(mock, false, strings.NewReader("n\n"))
	if exitCode != 1 {
		t.Fatalf("expected exit 1 when user declines, got %d", exitCode)
	}
}

func TestGuardCommandActiveSessionUserAccepts(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/home/user/project\tmain\n", ExitCode: 0},
			{Stdout: "UID  PID  CMD\n1000 42 claude --dangerously-skip-permissions\n", ExitCode: 0},
		},
	}

	exitCode := GuardCommand(mock, false, strings.NewReader("y\n"))
	if exitCode != 0 {
		t.Fatalf("expected exit 0 when user accepts, got %d", exitCode)
	}
}

func TestGuardCommandActiveSessionForceSkipsPrompt(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/home/user/project\tmain\n", ExitCode: 0},
			{Stdout: "UID  PID  CMD\n1000 42 claude --dangerously-skip-permissions\n", ExitCode: 0},
		},
	}

	// Empty stdin — would fail without force since no "y" input
	exitCode := GuardCommand(mock, true, strings.NewReader(""))
	if exitCode != 0 {
		t.Fatalf("expected exit 0 with --force, got %d", exitCode)
	}
}

func TestGuardCommandRunningContainerNoClaude(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			// docker ps — running container
			{Stdout: "claudebox-abc\tUp 5m\t/home/user/project\tmain\n", ExitCode: 0},
			// docker top — no claude process
			{Stdout: "UID  PID  CMD\n1000 1 tail -f /dev/null\n", ExitCode: 0},
		},
	}

	exitCode := GuardCommand(mock, false, strings.NewReader(""))
	if exitCode != 0 {
		t.Fatalf("expected exit 0 with no claude process, got %d", exitCode)
	}
}

func TestGuardCommandDefaultDeniesOnEmptyInput(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/home/user/project\tmain\n", ExitCode: 0},
			{Stdout: "UID  PID  CMD\n1000 42 claude --dangerously-skip-permissions\n", ExitCode: 0},
		},
	}

	// Empty input — default should be deny
	exitCode := GuardCommand(mock, false, strings.NewReader("\n"))
	if exitCode != 1 {
		t.Fatalf("expected exit 1 on empty input (default deny), got %d", exitCode)
	}
}
