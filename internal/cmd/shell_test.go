package cmd

import (
	"strings"
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestShellCommandRunning(t *testing.T) {
	setTermEnvForTest()
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0}, // RunInteractive (docker exec -it ... /bin/bash)
		},
	}

	exitCode := ShellCommand(mock)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	lastCall := mock.Calls[len(mock.Calls)-1]
	args := strings.Join(lastCall.Args, " ")
	if !strings.Contains(args, "/bin/bash") {
		t.Fatalf("last call should invoke /bin/bash: %s", args)
	}
}

func TestShellCommandNotRunning(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
		},
	}

	exitCode := ShellCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}
