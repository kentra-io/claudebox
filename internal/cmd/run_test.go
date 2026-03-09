package cmd

import (
	"strings"
	"testing"

	"github.com/swarmhq/claudebox/internal/config"
	"github.com/swarmhq/claudebox/internal/docker"
)

func TestRunCommandCallOrder(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0},                    // ensureImage (docker image inspect)
			{ExitCode: 0},                    // ensureNetwork (docker network inspect)
			{Stdout: "true\n", ExitCode: 0},  // ensureProxy (docker inspect → running)
			{Stdout: "false\n", ExitCode: 1}, // isRunning → not running
			{ExitCode: 0},                    // docker create
			{ExitCode: 0},                    // docker start
			{ExitCode: 0},                    // copyClaudeDir (tar | docker exec)
			{ExitCode: 0},                    // idle notification hook (docker exec sh -c)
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
}

func TestRunCommandReusesRunningContainer(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0},                   // ensureImage
			{ExitCode: 0},                   // ensureNetwork
			{Stdout: "true\n", ExitCode: 0}, // ensureProxy → running
			{Stdout: "true\n", ExitCode: 0}, // isRunning → yes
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
