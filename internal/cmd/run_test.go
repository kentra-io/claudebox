package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/swarmhq/claudebox/internal/config"
	"github.com/swarmhq/claudebox/internal/docker"
)

func init() {
	// Ensure terminal env vars are set so termEnvArgs() produces predictable output.
	// t.Setenv can't be used here since the goroutines in RunCommand race with test cleanup.
	// These are harmless process-wide values that don't affect other tests.
	for k, v := range map[string]string{
		"TERM":         "xterm-256color",
		"TERM_PROGRAM": "iTerm2.app",
	} {
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

func TestRunCommandCallOrder(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			// Results 0-2 are consumed concurrently (any order) by:
			// ensureImage, ensureNetwork, and agent isRunning.
			// All return exitCode 0 with empty stdout so isRunning → false
			// (stdout != "true") while ensureImage/ensureNetwork succeed.
			{ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			{ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			{ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			// Sequential from here:
			{Stdout: "true\n", ExitCode: 0}, // ensureProxy (docker inspect → running)
			{ExitCode: 0},                   // docker create
			{ExitCode: 0},                   // docker start
			{ExitCode: 0},                   // copyClaudeDir (tar | docker exec)
			{ExitCode: 0},                   // copyClaudeDir (sed settings.json rewrite)
			{ExitCode: 0},                   // idle notification hook (docker exec sh -c)
			{Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0}, // security
			{ExitCode: 0}, // docker exec credentials
			{ExitCode: 0}, // docker exec .claude.json
			{ExitCode: 0}, // docker exec -it claude (interactive)
		},
	}

	cfg := config.Defaults()
	exitCode := RunCommand(mock, cfg)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Verify the interactive claude call at the end
	lastCall := mock.Calls[len(mock.Calls)-1]
	args := strings.Join(lastCall.Args, " ")
	if !strings.Contains(args, "claude --dangerously-skip-permissions") {
		t.Fatalf("last call should invoke claude: %s", args)
	}
	if !strings.Contains(args, "--model sonnet") {
		t.Fatalf("should pass model: %s", args)
	}
	if !strings.Contains(args, "--max-turns 50") {
		t.Fatalf("should pass max-turns: %s", args)
	}
	// Verify terminal env vars are forwarded for Kitty keyboard protocol support
	if !strings.Contains(args, "-e TERM=") {
		t.Fatalf("should forward TERM env var: %s", args)
	}
	if !strings.Contains(args, "-e TERM_PROGRAM=") {
		t.Fatalf("should forward TERM_PROGRAM env var: %s", args)
	}
}

func TestRunCommandReusesRunningContainer(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			// Results 0-2 are consumed concurrently (any order) by:
			// ensureImage, ensureNetwork, and agent isRunning.
			// All return "true" + exitCode 0 so isRunning → true (reuse).
			// ensureImage/ensureNetwork only check exitCode.
			{Stdout: "true\n", ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			{Stdout: "true\n", ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			{Stdout: "true\n", ExitCode: 0}, // concurrent: ensureImage / ensureNetwork / isRunning
			// Sequential from here:
			{Stdout: "true\n", ExitCode: 0}, // ensureProxy → running
			{ExitCode: 0},                   // docker exec -it claude
		},
	}

	cfg := config.Defaults()
	exitCode := RunCommand(mock, cfg)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Should NOT have create/start/credential calls
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			t.Fatal("should not create container when already running")
		}
	}
}
