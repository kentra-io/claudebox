package cmd

import (
	"reflect"
	"strings"
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestParseExecArgsPlain(t *testing.T) {
	got, err := ParseExecArgs([]string{"mybox", "echo", "hi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := ExecArgs{Box: "mybox", Command: []string{"echo", "hi"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseExecArgsWorkdirBeforeBox(t *testing.T) {
	got, err := ParseExecArgs([]string{"--workdir", "/w", "mybox", "echo", "hi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Box != "mybox" || got.Workdir != "/w" {
		t.Fatalf("got %+v", got)
	}
	if !reflect.DeepEqual(got.Command, []string{"echo", "hi"}) {
		t.Fatalf("got command %v", got.Command)
	}
}

func TestParseExecArgsEnvFlagsInOrder(t *testing.T) {
	got, err := ParseExecArgs([]string{"-e", "A=1", "-e", "B=2", "mybox", "echo", "hi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(got.Env, []string{"A=1", "B=2"}) {
		t.Fatalf("got env %v", got.Env)
	}
}

func TestParseExecArgsCommandWithFlagLikeTokens(t *testing.T) {
	// Flags belonging to the child command (after <box>) must pass through
	// untouched, even though they look like cb-exec's own flags.
	got, err := ParseExecArgs([]string{"--workdir", "/w", "-e", "A=1", "mybox",
		"claude", "-p", "hello", "--agent", "role", "--output-format", "stream-json"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"claude", "-p", "hello", "--agent", "role", "--output-format", "stream-json"}
	if !reflect.DeepEqual(got.Command, want) {
		t.Fatalf("got command %v, want %v", got.Command, want)
	}
	if got.Box != "mybox" || got.Workdir != "/w" || !reflect.DeepEqual(got.Env, []string{"A=1"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseExecArgsMissingBox(t *testing.T) {
	_, err := ParseExecArgs([]string{})
	if err == nil {
		t.Fatal("expected error for missing box")
	}
}

func TestParseExecArgsMissingCommand(t *testing.T) {
	_, err := ParseExecArgs([]string{"mybox"})
	if err == nil {
		t.Fatal("expected error for missing command")
	}
}

func TestParseExecArgsWorkdirMissingValue(t *testing.T) {
	_, err := ParseExecArgs([]string{"--workdir"})
	if err == nil {
		t.Fatal("expected error for --workdir missing value")
	}
}

func TestParseExecArgsEnvMissingValue(t *testing.T) {
	_, err := ParseExecArgs([]string{"-e"})
	if err == nil {
		t.Fatal("expected error for -e missing value")
	}
}

func TestExecCommandPlainArgv(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0}, // RunInteractive (docker exec ...)
		},
	}

	exitCode := ExecCommand(mock, ExecArgs{Box: "mybox", Command: []string{"echo", "hi"}})
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	last := mock.Calls[len(mock.Calls)-1]
	want := []string{"exec", "-i", "mybox", "echo", "hi"}
	if !reflect.DeepEqual(last.Args, want) {
		t.Fatalf("got argv %v, want %v", last.Args, want)
	}
}

func TestExecCommandWorkdirAndEnvArgv(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0},
		},
	}

	args := ExecArgs{
		Box:     "boxname",
		Workdir: "/wt",
		Env:     []string{"A=1", "B=2"},
		Command: []string{"claude", "-p", "PROMPT", "--agent", "role", "--output-format", "stream-json"},
	}
	ExecCommand(mock, args)

	last := mock.Calls[len(mock.Calls)-1]
	want := []string{"exec", "-i", "-w", "/wt", "-e", "A=1", "-e", "B=2", "boxname",
		"claude", "-p", "PROMPT", "--agent", "role", "--output-format", "stream-json"}
	if !reflect.DeepEqual(last.Args, want) {
		t.Fatalf("got argv %v, want %v", last.Args, want)
	}
}

func TestExecCommandNoTTYFlag(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0},
		},
	}
	ExecCommand(mock, ExecArgs{Box: "mybox", Command: []string{"echo", "hi"}})
	last := mock.Calls[len(mock.Calls)-1]
	joined := strings.Join(last.Args, " ")
	if strings.Contains(joined, "-it") || strings.Contains(joined, " -t ") {
		t.Fatalf("exec must not allocate a TTY (-t), got argv %v", last.Args)
	}
}

func TestExecCommandExitCodePropagation(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 17}, // child command's nonzero exit
		},
	}
	exitCode := ExecCommand(mock, ExecArgs{Box: "mybox", Command: []string{"false"}})
	if exitCode != 17 {
		t.Fatalf("expected exit 17 propagated, got %d", exitCode)
	}
}

func TestExecCommandBoxNotRunning(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "inspect", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
		},
	}
	exitCode := ExecCommand(mock, ExecArgs{Box: "ghost-box", Command: []string{"echo", "hi"}})
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for non-running box, got %d", exitCode)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected only the inspect call, got %d calls: %v", len(mock.Calls), mock.Calls)
	}
}
