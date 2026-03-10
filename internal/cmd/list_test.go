package cmd

import (
	"bytes"
	"strings"
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestListCommandEmpty(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "", ExitCode: 0},
		},
	}

	var buf bytes.Buffer
	exitCode := ListCommand(mock, &buf)

	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if !strings.Contains(buf.String(), "No claudebox containers found") {
		t.Fatalf("expected empty message, got %q", buf.String())
	}
}

func TestListCommandWithContainers(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/foo\tmain\n", ExitCode: 0},
		},
	}

	var buf bytes.Buffer
	exitCode := ListCommand(mock, &buf)

	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	output := buf.String()
	if !strings.Contains(output, "NAME") || !strings.Contains(output, "STATUS") {
		t.Fatalf("expected table header, got %q", output)
	}
	if !strings.Contains(output, "claudebox-abc") {
		t.Fatalf("expected container name in output, got %q", output)
	}
	if !strings.Contains(output, "/foo") {
		t.Fatalf("expected project path in output, got %q", output)
	}
}

func TestListCommandDockerFail(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 1},
		},
	}

	var buf bytes.Buffer
	exitCode := ListCommand(mock, &buf)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}
