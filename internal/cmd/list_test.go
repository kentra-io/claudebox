package cmd

import (
	"os"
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

	// Capture stdout
	r, w, _ := os.Pipe()
	origStdout := os.Stdout
	os.Stdout = w

	exitCode := ListCommand(mock)

	w.Close()
	os.Stdout = origStdout

	buf := make([]byte, 1024)
	n, _ := r.Read(buf)
	output := string(buf[:n])

	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if !strings.Contains(output, "No claudebox containers found") {
		t.Fatalf("expected empty message, got %q", output)
	}
}

func TestListCommandWithContainers(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "claudebox-abc\tUp 5m\t/foo\tmain\n", ExitCode: 0},
		},
	}

	// Capture stdout
	r, w, _ := os.Pipe()
	origStdout := os.Stdout
	os.Stdout = w

	exitCode := ListCommand(mock)

	w.Close()
	os.Stdout = origStdout

	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	output := string(buf[:n])

	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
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

	exitCode := ListCommand(mock)
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}
