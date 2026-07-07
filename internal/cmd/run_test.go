package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

// testGetenv returns a getenv function for tests that provides terminal env vars
// without touching os.Setenv.
func testGetenv() func(string) string {
	env := map[string]string{
		"TERM":         "xterm-256color",
		"TERM_PROGRAM": "iTerm2.app",
	}
	return func(key string) string { return env[key] }
}

// newRunCommandMock returns a MockCommander that handles the full RunCommand
// happy path (new container, bind-mount mode) using matchers for concurrent
// calls and sequential results for the deterministic portion.
func newRunCommandMock() *docker.MockCommander {
	return &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// Concurrent: EnsureImage, EnsureNetwork, agent IsRunning
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// Proxy IsRunning → true
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{
				Stdout: `{"loggedIn":true}`, ExitCode: 0,
			}},
			// Credentials from Keychain
			{Name: "security", Result: docker.MockResult{
				Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0,
			}},
			// Git identity reads (bind-mount mode)
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			// Agent IsRunning → false (concurrent, falls to sequential because
			// agent name doesn't match proxy matcher)
			{Stdout: "false\n", ExitCode: 0},
			// docker create
			{ExitCode: 0},
			// docker start
			{ExitCode: 0},
			// home symlink provisioner (bind-mount mode)
			{ExitCode: 0},
			// docker exec credentials
			{ExitCode: 0},
			// docker exec .claude.json
			{ExitCode: 0},
			// docker exec -it claude (interactive)
			{ExitCode: 0},
		},
	}
}

func TestRunCommandInvokesClaude(t *testing.T) {
	mock := newRunCommandMock()

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	lastCall := mock.Calls[len(mock.Calls)-1]
	args := strings.Join(lastCall.Args, " ")
	if !strings.Contains(args, "claude --dangerously-skip-permissions") {
		t.Fatalf("last call should invoke claude: %s", args)
	}
	if !strings.Contains(args, "--model opus") {
		t.Fatalf("should pass model: %s", args)
	}
	if !strings.Contains(args, "--max-turns 50") {
		t.Fatalf("should pass max-turns: %s", args)
	}
}

func TestRunCommandForwardsTermEnv(t *testing.T) {
	mock := newRunCommandMock()

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	lastCall := mock.Calls[len(mock.Calls)-1]
	args := strings.Join(lastCall.Args, " ")
	if !strings.Contains(args, "-e TERM=xterm-256color") {
		t.Fatalf("should forward TERM env var: %s", args)
	}
	if !strings.Contains(args, "-e TERM_PROGRAM=iTerm2.app") {
		t.Fatalf("should forward TERM_PROGRAM env var: %s", args)
	}
}

func TestRunCommandNewContainer(t *testing.T) {
	mock := newRunCommandMock()

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Verify create and provision calls are present
	hasCreate := false
	hasCredentials := false
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			hasCreate = true
		}
		if call.Name == "security" {
			hasCredentials = true
		}
	}
	if !hasCreate {
		t.Fatal("expected docker create call")
	}
	if !hasCredentials {
		t.Fatal("expected security call for credentials")
	}
}

// TestRunCommandWiresOverlayAndReadOnlyPaths proves RunCommand threads
// cfg.Provisioning.SkillsOverlay/PluginsOverlay/ReadOnlyPaths through to the
// docker create call — the per-agent overlay + `:ro` rider seam
// (orchestration.md §8). A relative read-only path is resolved against the
// project root (cwd); an absolute one is passed through unchanged.
func TestRunCommandWiresOverlayAndReadOnlyPaths(t *testing.T) {
	mock := newRunCommandMock()

	cfg := config.Defaults()
	cfg.Provisioning.SkillsOverlay = "/overlays/implementer/skills"
	cfg.Provisioning.PluginsOverlay = "/overlays/implementer/plugins"
	cfg.Provisioning.ReadOnlyPaths = []string{"spec.md", "/abs/tasks.md"}

	exitCode := RunCommand(mock, cfg, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	var createArgs string
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			createArgs = args
			break
		}
	}
	if createArgs == "" {
		t.Fatal("expected docker create call")
	}

	if !strings.Contains(createArgs, "-v /overlays/implementer/skills:") || !strings.Contains(createArgs, "/skills") {
		t.Errorf("missing skills overlay mount in: %s", createArgs)
	}
	if !strings.Contains(createArgs, "-v /overlays/implementer/plugins:") || !strings.Contains(createArgs, "/plugins") {
		t.Errorf("missing plugins overlay mount in: %s", createArgs)
	}
	wantSpecMount := "-v " + filepath.Join(cwd, "spec.md") + ":" + filepath.Join(cwd, "spec.md") + ":ro"
	if !strings.Contains(createArgs, wantSpecMount) {
		t.Errorf("missing resolved relative read-only mount %q in: %s", wantSpecMount, createArgs)
	}
	if !strings.Contains(createArgs, "-v /abs/tasks.md:/abs/tasks.md:ro") {
		t.Errorf("missing absolute read-only mount in: %s", createArgs)
	}
}

func TestRunCommandReusesRunningContainer(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// All IsRunning checks → true (agent running, proxy running)
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0}, // docker exec -it claude
		},
	}

	cfg := config.Defaults()
	exitCode := RunCommand(mock, cfg, testGetenv())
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

func TestRunCommandRestartsStoppedContainer(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// Proxy IsRunning → true
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{
				Stdout: `{"loggedIn":true}`, ExitCode: 0,
			}},
			// Credentials from Keychain
			{Name: "security", Result: docker.MockResult{
				Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0,
			}},
			// Git identity reads (bind-mount mode)
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			// Agent IsRunning → false
			{Stdout: "false\n", ExitCode: 0},
			// docker create fails (container already exists — stopped)
			{ExitCode: 1, Stderr: "name is already in use"},
			// docker start (restart the stopped container)
			{ExitCode: 0},
			// home symlink provisioner (bind-mount mode)
			{ExitCode: 0},
			// docker exec credentials
			{ExitCode: 0},
			// docker exec .claude.json
			{ExitCode: 0},
			// docker exec -it claude (interactive)
			{ExitCode: 0},
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Verify docker start was called (not just create)
	hasStart := false
	hasCreate := false
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			hasCreate = true
		}
		if len(call.Args) >= 2 && call.Args[0] == "start" && call.Args[1] != "claudebox-socket-proxy" {
			hasStart = true
		}
	}
	if !hasCreate {
		t.Fatal("expected docker create attempt")
	}
	if !hasStart {
		t.Fatal("expected docker start call for stopped container")
	}
}

func TestRunCommandUsesProjectImage(t *testing.T) {
	// Create a project dir with .claudebox/Dockerfile.
	// git init is required so CanonicalProjectRoot resolves to this temp dir
	// rather than the parent repo (GOTMPDIR places temp dirs inside the project tree).
	tmp := t.TempDir()
	claudeboxDir := filepath.Join(tmp, ".claudebox")
	os.MkdirAll(claudeboxDir, 0o755)
	os.WriteFile(filepath.Join(claudeboxDir, "Dockerfile"), []byte("FROM claudebox-agent:latest"), 0o644)
	exec.Command("git", "init", tmp).Run()

	origDir, _ := os.Getwd()
	defer os.Chdir(origDir)
	os.Chdir(tmp)

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// Concurrent: EnsureImage, EnsureNetwork
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// Proxy IsRunning → true
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{
				Stdout: `{"loggedIn":true}`, ExitCode: 0,
			}},
			// Credentials from Keychain
			{Name: "security", Result: docker.MockResult{
				Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0,
			}},
			// Git identity reads (bind-mount mode)
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			// Agent IsRunning → false
			{Stdout: "false\n", ExitCode: 0},
			// docker create
			{ExitCode: 0},
			// docker start
			{ExitCode: 0},
			// home symlink provisioner (bind-mount mode)
			{ExitCode: 0},
			// docker exec credentials
			{ExitCode: 0},
			// docker exec .claude.json
			{ExitCode: 0},
			// docker exec -it claude (interactive)
			{ExitCode: 0},
		},
	}

	cfg := config.Defaults()
	exitCode := RunCommand(mock, cfg, testGetenv())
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

func TestRunCommandBindMountSkipsHookInjection(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// Concurrent: EnsureImage, EnsureNetwork, agent IsRunning
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// Proxy IsRunning → true
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{
				Stdout: `{"loggedIn":true}`, ExitCode: 0,
			}},
			// Credentials from Keychain
			{Name: "security", Result: docker.MockResult{
				Stdout: `{"claudeAiOauth":{"accessToken":"tok"}}`, ExitCode: 0,
			}},
			// Git identity reads (bind-mount mode)
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			// Agent IsRunning → false
			{Stdout: "false\n", ExitCode: 0},
			// docker create
			{ExitCode: 0},
			// docker start
			{ExitCode: 0},
			// home symlink provisioner
			{ExitCode: 0},
			// docker exec credentials
			{ExitCode: 0},
			// docker exec .claude.json
			{ExitCode: 0},
			// docker exec -it claude (interactive)
			{ExitCode: 0},
		},
	}

	cfg := config.Defaults() // default is bind-mount

	exitCode := RunCommand(mock, cfg, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Verify no hook injection calls (no jq/settings.json manipulation)
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "settings.json") && strings.Contains(args, "jq") {
			t.Fatalf("bind mount mode should not inject hooks: %s", args)
		}
	}

	// Verify no CopyClaudeDir calls
	for _, call := range mock.Calls {
		if call.Name == "sh" {
			t.Fatalf("bind mount mode should not invoke sh (CopyClaudeDir): %v", call.Args)
		}
	}
}

func TestRunCommandImageFail(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// EnsureImage fails (image not found)
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 1}},
			// EnsureNetwork succeeds
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// IsRunning for agent container
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for image failure, got %d", exitCode)
	}
}

func TestRunCommandNetworkFail(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// EnsureImage succeeds
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			// EnsureNetwork: inspect fails, then create fails
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 1}},
			{Name: "docker", ArgPat: "network create", Result: docker.MockResult{ExitCode: 1, Stderr: "net fail"}},
			// IsRunning for agent container
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for network failure, got %d", exitCode)
	}
}

func TestRunCommandProxyFail(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// EnsureImage succeeds
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			// EnsureNetwork succeeds
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// IsRunning always returns false (agent + proxy)
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
			// proxy rm -f (cleanup)
			{Name: "docker", ArgPat: "rm -f", Result: docker.MockResult{ExitCode: 0}},
			// proxy docker run -d fails
			{Name: "docker", ArgPat: "run -d", Result: docker.MockResult{ExitCode: 1, Stderr: "proxy fail"}},
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for proxy failure, got %d", exitCode)
	}
}

func TestRunCommandCreateFail(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			// EnsureImage succeeds
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			// EnsureNetwork succeeds
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// Proxy IsRunning → true (matches inspect ... claudebox-socket-proxy)
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{
				Stdout: `{"loggedIn":true}`, ExitCode: 0,
			}},
			// docker create fails
			{Name: "docker", ArgPat: "create --name", Result: docker.MockResult{ExitCode: 1, Stderr: "create fail"}},
		},
		Results: []docker.MockResult{
			// IsRunning for agent → false (concurrent call)
			{Stdout: "false\n", ExitCode: 0},
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for create failure, got %d", exitCode)
	}
}

func TestBuildContextBundleLegacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir) // no ~/.claude → ClaudeDirProvisioner is a noop

	credJSON := `{"claudeAiOauth":{"accessToken":"tok"}}`
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	legacyTrue := true
	falseVal := false
	cfg := config.Defaults()
	cfg.Provisioning.LegacyClaudeDir = &legacyTrue
	cfg.Provisioning.BindClaudeDir = &falseVal

	bundle := buildContextBundle(mock, cfg, "/proj")
	if err := bundle.Provision("c"); err != nil {
		t.Fatal(err)
	}
	// 3 credential calls + 2 git config reads (user.name, user.email)
	if len(mock.Calls) != 5 {
		t.Fatalf("expected 5 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}
}

func TestBuildContextBundleBindMount(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	credJSON := `{"claudeAiOauth":{"accessToken":"tok"}}`
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
		Results: []docker.MockResult{
			{ExitCode: 0},                   // docker exec (home symlink)
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	cfg := config.Defaults() // default is now bind-mount

	bundle := buildContextBundle(mock, cfg, "/proj")
	if err := bundle.Provision("c"); err != nil {
		t.Fatal(err)
	}

	// Should have: docker exec symlink + security + docker exec credentials + docker exec .claude.json + 2 git config reads
	if len(mock.Calls) != 6 {
		t.Fatalf("expected 6 calls, got %d", len(mock.Calls))
	}
	// First call should be the home symlink provisioner
	if mock.Calls[0].Name != "docker" {
		t.Fatalf("first call should be docker (symlink), got %q", mock.Calls[0].Name)
	}
	symlinkArgs := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(symlinkArgs, "ln -sfn") || !strings.Contains(symlinkArgs, "/home/agent/.claude") {
		t.Fatalf("first call should create home symlink: %s", symlinkArgs)
	}
	// Should NOT have CopyClaudeDir calls (sh -c with tar)
	for _, call := range mock.Calls {
		if call.Name == "sh" {
			t.Fatalf("bind mount mode should not invoke sh (CopyClaudeDir): %v", call.Args)
		}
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
		Matchers: []docker.MockMatcher{
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
		},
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
	cfg.Provisioning.BindClaudeDir = &falseVal
	cfg.Provisioning.Elements = []string{"mcp_servers"}

	bundle := buildContextBundle(mock, cfg, "/proj")
	if err := bundle.Provision("c"); err != nil {
		t.Fatal(err)
	}
	// 4 credential/MCP calls + 2 git config reads (user.name, user.email)
	if len(mock.Calls) != 6 {
		t.Fatalf("expected 6 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}
	if !strings.Contains(mock.Calls[3].Input, "mcpServers") {
		t.Fatalf("call 3 input should contain mcpServers: %s", mock.Calls[3].Input)
	}
}
