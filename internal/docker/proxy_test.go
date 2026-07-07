package docker

import (
	"strings"
	"testing"
)

func TestEnsureSocketProxySkipsWhenRunning(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "true\n", ExitCode: 0}, // inspect → running
		},
	}

	err := EnsureSocketProxy(mock, "claudebox-net", false)
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call (inspect), got %d", len(mock.Calls))
	}
}

func TestEnsureSocketProxyStartsNew(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "false\n", ExitCode: 1}, // inspect → not running
			{ExitCode: 0},                    // rm -f (cleanup)
			{ExitCode: 0},                    // docker run
			{Stdout: "true\n", ExitCode: 0},  // inspect → running (verification)
		},
	}

	err := EnsureSocketProxy(mock, "claudebox-net", false)
	if err != nil {
		t.Fatal(err)
	}

	// Find the docker run call and verify args
	var runArgs string
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "run -d") {
			runArgs = args
			break
		}
	}

	if runArgs == "" {
		t.Fatal("no docker run call found")
	}

	checks := []string{
		"--name claudebox-socket-proxy",
		"--network claudebox-net",
		"--restart unless-stopped",
		"/var/run/docker.sock:/var/run/docker.sock:ro",
		"claudebox-socket-proxy:latest",
		"-listenip 0.0.0.0",
		"-allowfrom 0.0.0.0/0",
		"-blockunsafe",
		"-droppublishports",
		"-rewritecontainernames",
		"-worktreevisibility",
		"-loglevel WARN",
	}

	for _, check := range checks {
		if !strings.Contains(runArgs, check) {
			t.Errorf("missing arg %q in: %s", check, runArgs)
		}
	}

	if strings.Contains(runArgs, "-allownestedbox") {
		t.Errorf("default (allowNestedBox=false) must not pass -allownestedbox, got: %s", runArgs)
	}
}

func TestEnsureSocketProxyAllowNestedBox(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "false\n", ExitCode: 1}, // inspect → not running
			{ExitCode: 0},                    // rm -f (cleanup)
			{ExitCode: 0},                    // docker run
			{Stdout: "true\n", ExitCode: 0},  // inspect → running (verification)
		},
	}

	err := EnsureSocketProxy(mock, "claudebox-net", true)
	if err != nil {
		t.Fatal(err)
	}

	var runArgs string
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "run -d") {
			runArgs = args
			break
		}
	}

	if runArgs == "" {
		t.Fatal("no docker run call found")
	}

	if !strings.Contains(runArgs, "-allownestedbox") {
		t.Errorf("allowNestedBox=true must pass -allownestedbox, got: %s", runArgs)
	}
}
