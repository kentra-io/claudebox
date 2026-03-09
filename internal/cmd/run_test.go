package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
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
			{Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0}, // security
			{ExitCode: 0}, // docker exec credentials
			{ExitCode: 0}, // docker exec .claude.json
			{ExitCode: 0}, // idle notification hook (docker exec sh -c)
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

func TestRunCommandUsesProjectImage(t *testing.T) {
	// Create a project dir with .claudebox/Dockerfile
	tmp := t.TempDir()
	claudeboxDir := filepath.Join(tmp, ".claudebox")
	os.MkdirAll(claudeboxDir, 0o755)
	os.WriteFile(filepath.Join(claudeboxDir, "Dockerfile"), []byte("FROM claudebox-agent:latest"), 0o644)

	origDir, _ := os.Getwd()
	defer os.Chdir(origDir)
	os.Chdir(tmp)

	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0},                   // concurrent: ensureImage / ensureNetwork / isRunning
			{ExitCode: 0},                   // concurrent: ensureImage / ensureNetwork / isRunning
			{ExitCode: 0},                   // concurrent: ensureImage / ensureNetwork / isRunning
			{Stdout: "true\n", ExitCode: 0}, // ensureProxy → running
			{ExitCode: 0},                   // docker create
			{ExitCode: 0},                   // docker start
			{ExitCode: 0},                   // copyClaudeDir (tar | docker exec)
			{ExitCode: 0},                   // copyClaudeDir (sed settings.json rewrite)
			{Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0}, // security
			{ExitCode: 0}, // docker exec credentials
			{ExitCode: 0}, // docker exec .claude.json
			{ExitCode: 0}, // idle notification hook
			{ExitCode: 0}, // docker exec -it claude
		},
	}

	cfg := config.Defaults()
	exitCode := RunCommand(mock, cfg)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Find the docker create call and verify it uses the project image.
	// os.Getwd() resolves symlinks (e.g. /var → /private/var on macOS),
	// so the resolved path must be used for the expected image name.
	resolvedTmp, _ := filepath.EvalSymlinks(tmp)
	expectedImage := naming.ProjectImageName(resolvedTmp)
	found := false
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			if !strings.Contains(args, expectedImage) {
				t.Fatalf("docker create should use project image %q, got: %s", expectedImage, args)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("docker create call not found")
	}
}

func TestBuildContextBundleLegacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir) // no ~/.claude → ClaudeDirProvisioner is a noop

	credJSON := `{"claudeAiOauth":{"accessToken":"tok"}}`
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	cfg := config.Defaults()
	bundle := buildContextBundle(mock, cfg, "/proj")
	if err := bundle.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}
}

func TestBuildContextBundleNonLegacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	claudeJSON := []byte(`{"mcpServers": {"/proj": {"cmd": "npx"}}}`)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), claudeJSON, 0600); err != nil {
		t.Fatal(err)
	}

	credJSON := `{"claudeAiOauth":{"accessToken":"tok"}}`
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json onboarding)
			{ExitCode: 0},                   // docker exec write ~/.claude.json (MCP)
		},
	}

	falseVal := false
	cfg := config.Defaults()
	cfg.Provisioning.LegacyClaudeDir = &falseVal
	cfg.Provisioning.Elements = []string{"mcp_servers"}

	bundle := buildContextBundle(mock, cfg, "/proj")
	if err := bundle.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 4 {
		t.Fatalf("expected 4 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}
	if !strings.Contains(mock.Calls[3].Input, "mcpServers") {
		t.Fatalf("last call input should contain mcpServers: %s", mock.Calls[3].Input)
	}
}
