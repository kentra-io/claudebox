package cmd

import (
	"bytes"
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

// TestRunCommandWiresReadOnlyPaths proves RunCommand threads
// cfg.Provisioning.ReadOnlyPaths through to the docker create call — the `:ro`
// rider seam (orchestration.md §5.3/§8). A relative read-only path is resolved
// against the project root (cwd); an absolute one is passed through unchanged.
func TestRunCommandWiresReadOnlyPaths(t *testing.T) {
	mock := newRunCommandMock()

	cfg := config.Defaults()
	cfg.Provisioning.ReadOnlyPaths = []string{"spec.md", "/abs/tasks.md"}

	exitCode := RunCommand(mock, cfg, RunOpts{}, testGetenv())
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

	wantSpecMount := "-v " + filepath.Join(cwd, "spec.md") + ":" + filepath.Join(cwd, "spec.md") + ":ro"
	if !strings.Contains(createArgs, wantSpecMount) {
		t.Errorf("missing resolved relative read-only mount %q in: %s", wantSpecMount, createArgs)
	}
	if !strings.Contains(createArgs, "-v /abs/tasks.md:/abs/tasks.md:ro") {
		t.Errorf("missing absolute read-only mount in: %s", createArgs)
	}
}

// TestRunCommandClaudeDirSource proves the per-agent claude_dir_source mode:
// (a) NO host ~/.claude / ~/.agents is bound into the container (create args
// carry no .claude bind), (b) the materialized .claude source is COPIED in (sh
// copy invoked), and (c) credentials are injected from a FILE into the
// container path only. It uses a host getenv (no CLAUDEBOX_CONTAINER_NAME), so
// the credential source resolves to $HOME/.claude/.credentials.json.
func TestRunCommandClaudeDirSource(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	credJSON := `{"claudeAiOauth":{"accessToken":"tok","expiresAt":"2999-01-01T00:00:00Z"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(credJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	// The materialized source .claude must exist (CopyClaudeDirFrom stats it).
	source := filepath.Join(t.TempDir(), ".agent-claude")
	if err := os.MkdirAll(filepath.Join(source, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":true}`, ExitCode: 0}},
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
			{Name: "sh", Result: docker.MockResult{ExitCode: 0}}, // copy claude_dir_source
		},
		Results: []docker.MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
			{ExitCode: 0}, // docker exec -i inject .credentials.json
			{ExitCode: 0}, // docker exec -i write .claude.json
			{ExitCode: 0}, // docker exec -it claude
		},
	}

	cfg := config.Defaults()
	cfg.Provisioning.ClaudeDirSource = source

	exitCode := RunCommand(mock, cfg, RunOpts{}, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	var createArgs string
	var sawCopy, sawCredInject bool
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			createArgs = args
		}
		if call.Name == "sh" && strings.Contains(args, source) {
			sawCopy = true
		}
		if call.Name == "docker" && strings.Contains(args, "/home/agent/.claude/.credentials.json") {
			sawCredInject = true
			// The token blob is piped as stdin, targeting the container path only.
			if !strings.Contains(call.Input, "accessToken") {
				t.Errorf("credential inject should pipe the token blob, got input: %q", call.Input)
			}
		}
	}
	if createArgs == "" {
		t.Fatal("expected docker create call")
	}
	// No host ~/.claude / ~/.agents bind in claude_dir_source mode.
	if strings.Contains(createArgs, ".claude:") || strings.Contains(createArgs, ".agents:") {
		t.Errorf("claude_dir_source mode must not bind host ~/.claude/~/.agents, got: %s", createArgs)
	}
	if !sawCopy {
		t.Error("expected the materialized claude_dir_source to be copied (sh copy call)")
	}
	if !sawCredInject {
		t.Error("expected .credentials.json injected into the container")
	}
}

// TestRunEnvAuthSkipsCredentialsInjection proves the env_auth knob (harness
// issue #3) is provably independent of the host's Claude session: with
// claude_dir_source + env_auth: true, `claude auth status` reports
// loggedIn:false (the exact dead-rotating-session condition the feature
// exists to route around) and RunCommand must still succeed — no credentials
// file is resolved or injected, no auth-status gate blocks box creation, and
// the caller authenticates the box later via CLAUDE_CODE_OAUTH_TOKEN on
// `docker exec` instead. The materialized .claude source is still copied in,
// unchanged. Uses --detach (no terminal) so a real gate failure would surface
// as a clean exit 1 rather than an interactive login attempt.
func TestRunEnvAuthSkipsCredentialsInjection(t *testing.T) {
	home := t.TempDir()
	// Deliberately NOT creating home/.claude/.credentials.json: env_auth mode
	// must never need it, and resolveCredentialsSource must never be called.
	t.Setenv("HOME", home)

	source := filepath.Join(t.TempDir(), ".agent-claude")
	if err := os.MkdirAll(filepath.Join(source, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// The host's rotating session is DEAD — this is the incident condition
			// env_auth exists to route around. The gate must not block on it.
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
			{Name: "git", ArgPat: "config --global", Result: docker.MockResult{ExitCode: 1}},
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "false\n", ExitCode: 0}},
			{Name: "sh", Result: docker.MockResult{ExitCode: 0}}, // copy claude_dir_source
		},
		Results: []docker.MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
			// --detach: no interactive claude session at the end.
		},
	}

	cfg := config.Defaults()
	cfg.Provisioning.ClaudeDirSource = source
	envAuth := true
	cfg.Provisioning.EnvAuth = &envAuth

	var out bytes.Buffer
	exitCode := RunCommand(mock, cfg, RunOpts{Detach: true, Out: &out}, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0 (env_auth box must not be blocked by a dead host session), got %d; stderr path not captured here, see mock.Calls", exitCode)
	}
	if strings.TrimSpace(out.String()) == "" {
		t.Fatal("expected the detached container name to be printed on success")
	}
	for _, call := range mock.Calls {
		if call.Name == "claude" && len(call.Args) >= 2 && call.Args[0] == "auth" && call.Args[1] == "login" {
			t.Fatal("env_auth box must never attempt claude auth login — host session state is irrelevant")
		}
	}

	var sawCopy bool
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, ".credentials.json") {
			t.Errorf("env_auth mode must not touch .credentials.json, got call: %s %s", call.Name, args)
		}
		if call.Name == "sh" && strings.Contains(args, source) {
			sawCopy = true
		}
	}
	if !sawCopy {
		t.Error("expected the materialized claude_dir_source to still be copied (sh copy call)")
	}
}

// TestRunCommandClaudeDirSourceWithoutEnvAuthStillGatesOnAuth is the regression
// pin for the env_auth fix above: a plain claude_dir_source box (env_auth NOT
// set) must still be blocked by the auth-status gate when the host session is
// dead — the skip in RunCommand is conditioned on BOTH HasClaudeDirSource()
// AND IsEnvAuth(), not on claude_dir_source alone.
func TestRunCommandClaudeDirSourceWithoutEnvAuthStillGatesOnAuth(t *testing.T) {
	source := filepath.Join(t.TempDir(), ".agent-claude")
	if err := os.MkdirAll(filepath.Join(source, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}

	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{Stdout: "false\n", ExitCode: 0}, // agent IsRunning → false
		},
	}

	cfg := config.Defaults()
	cfg.Provisioning.ClaudeDirSource = source
	// env_auth deliberately left unset (false).

	exitCode := RunCommand(mock, cfg, RunOpts{Detach: true}, testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 — claude_dir_source without env_auth must still gate on host auth status, got %d", exitCode)
	}
}

// TestResolveCredentialsSource covers locating the host .credentials.json that
// the claude_dir_source mode injects. In-box (CLAUDEBOX_CONTAINER_NAME set) it
// self-inspects the box's OWN mounts to find the real host Source of its
// ~/.claude bind and appends .credentials.json — the macOS keychain isn't
// available on Linux in-box. On the host it falls back to
// $HOME/.claude/.credentials.json with no docker inspect round-trip.
func TestResolveCredentialsSource(t *testing.T) {
	const selfMounts = `[
		{"Type":"bind","Source":"/Users/alice/code/parent","Destination":"/Users/alice/code/parent","RW":true},
		{"Type":"bind","Source":"/Users/alice/.claude","Destination":"/Users/alice/.claude","RW":true}
	]`
	const noClaudeMounts = `[
		{"Type":"bind","Source":"/Users/alice/code/parent","Destination":"/Users/alice/code/parent","RW":true}
	]`
	inBoxLookup := func(k string) string {
		if k == "CLAUDEBOX_CONTAINER_NAME" {
			return "claudebox-outer"
		}
		return ""
	}

	t.Run("in-box self-inspects to find host .credentials.json", func(t *testing.T) {
		mock := &docker.MockCommander{
			Matchers: []docker.MockMatcher{
				{Name: "docker", ArgPat: ".Mounts", Result: docker.MockResult{Stdout: selfMounts, ExitCode: 0}},
			},
		}
		got := resolveCredentialsSource(mock, inBoxLookup)
		if got != "/Users/alice/.claude/.credentials.json" {
			t.Errorf("got %q, want /Users/alice/.claude/.credentials.json", got)
		}
	})

	t.Run("in-box without a .claude mount returns empty", func(t *testing.T) {
		mock := &docker.MockCommander{
			Matchers: []docker.MockMatcher{
				{Name: "docker", ArgPat: ".Mounts", Result: docker.MockResult{Stdout: noClaudeMounts, ExitCode: 0}},
			},
		}
		if got := resolveCredentialsSource(mock, inBoxLookup); got != "" {
			t.Errorf("expected empty when no .claude mount, got %q", got)
		}
	})

	t.Run("in-box inspect error returns empty", func(t *testing.T) {
		mock := &docker.MockCommander{
			Matchers: []docker.MockMatcher{
				{Name: "docker", ArgPat: ".Mounts", Result: docker.MockResult{Stderr: "No such object", ExitCode: 1}},
			},
		}
		if got := resolveCredentialsSource(mock, inBoxLookup); got != "" {
			t.Errorf("expected empty on inspect error, got %q", got)
		}
	})

	t.Run("host falls back to $HOME/.claude with no docker inspect", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		mock := &docker.MockCommander{} // must NOT be invoked on the host path
		hostLookup := func(string) string { return "" }

		got := resolveCredentialsSource(mock, hostLookup)
		if got != filepath.Join(dir, ".claude", ".credentials.json") {
			t.Errorf("got %q, want %q", got, filepath.Join(dir, ".claude", ".credentials.json"))
		}
		if len(mock.Calls) != 0 {
			t.Fatalf("host path must not call docker inspect, got %d calls: %+v", len(mock.Calls), mock.Calls)
		}
	})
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
	exitCode := RunCommand(mock, cfg, RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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
	exitCode := RunCommand(mock, cfg, RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, cfg, RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{}, testGetenv())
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

	bundle := buildContextBundle(mock, cfg, "/proj", "")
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

	bundle := buildContextBundle(mock, cfg, "/proj", "")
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

	bundle := buildContextBundle(mock, cfg, "/proj", "")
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

// hasInteractiveClaude reports whether any recorded call is the interactive
// `docker exec -it ... claude --dangerously-skip-permissions` session — the
// step --detach must skip.
func hasInteractiveClaude(mock *docker.MockCommander) bool {
	for _, call := range mock.Calls {
		if strings.Contains(strings.Join(call.Args, " "), "claude --dangerously-skip-permissions") {
			return true
		}
	}
	return false
}

// expectedContainerName mirrors RunCommand's name derivation for the cwd.
func expectedContainerName() string {
	cwd, _ := os.Getwd()
	return naming.ContainerName(cwd, naming.DetectWorktree())
}

// TestRunCommandDetachNewContainer: --detach ensures/creates/provisions the box
// but skips the interactive session — exit 0, container name on stdout, no
// `docker exec -it ... claude` call.
func TestRunCommandDetachNewContainer(t *testing.T) {
	mock := newRunCommandMock()
	var out bytes.Buffer

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{Detach: true, Out: &out}, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if hasInteractiveClaude(mock) {
		t.Fatal("--detach must not attach an interactive claude session")
	}
	// The box is still created and provisioned.
	hasCreate := false
	for _, call := range mock.Calls {
		if strings.Contains(strings.Join(call.Args, " "), "create --name") {
			hasCreate = true
		}
	}
	if !hasCreate {
		t.Fatal("expected docker create call (box must be ensured)")
	}
	if got := strings.TrimSpace(out.String()); got != expectedContainerName() {
		t.Fatalf("expected container name %q on stdout, got %q", expectedContainerName(), got)
	}
}

// TestRunCommandDetachProvisionFail: a real provisioning failure under --detach
// must surface as exit 1 (not masked by the detach success path) and print no
// container name.
func TestRunCommandDetachProvisionFail(t *testing.T) {
	mock := newRunCommandMock()
	// Make the required CredentialsProvisioner fail: keychain returns a blob
	// without claudeAiOauth.accessToken → validateOAuthCredentials rejects it.
	for i := range mock.Matchers {
		if mock.Matchers[i].Name == "security" {
			mock.Matchers[i].Result = docker.MockResult{Stdout: `{"invalid":true}`, ExitCode: 0}
		}
	}
	var out bytes.Buffer

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{Detach: true, Out: &out}, testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 on provisioning failure, got %d", exitCode)
	}
	if strings.TrimSpace(out.String()) != "" {
		t.Fatalf("must not print container name on failure, got %q", out.String())
	}
}

// TestRunCommandDetachAuthFailNoInteractiveLogin: under --detach, a failing auth
// check must fail fast (exit 1) and NEVER launch the interactive
// `claude auth login` (there is no terminal).
func TestRunCommandDetachAuthFailNoInteractiveLogin(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "claudebox-socket-proxy", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
			// CheckAuthStatus → NOT logged in
			{Name: "claude", ArgPat: "auth status", Result: docker.MockResult{Stdout: `{"loggedIn":false}`, ExitCode: 0}},
		},
		Results: []docker.MockResult{
			{Stdout: "false\n", ExitCode: 0}, // agent IsRunning → false
		},
	}

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{Detach: true}, testGetenv())
	if exitCode != 1 {
		t.Fatalf("expected exit 1 on auth failure, got %d", exitCode)
	}
	for _, call := range mock.Calls {
		if call.Name == "claude" && len(call.Args) >= 2 && call.Args[0] == "auth" && call.Args[1] == "login" {
			t.Fatal("--detach must not launch interactive `claude auth login`")
		}
	}
	if hasInteractiveClaude(mock) {
		t.Fatal("--detach must not attach an interactive claude session")
	}
}

// TestRunCommandDetachAlreadyRunning: --detach against an already-running box is
// idempotent — no create/provision, name printed, exit 0.
func TestRunCommandDetachAlreadyRunning(t *testing.T) {
	mock := &docker.MockCommander{
		Matchers: []docker.MockMatcher{
			{Name: "docker", ArgPat: "image inspect", Result: docker.MockResult{ExitCode: 0}},
			{Name: "docker", ArgPat: "network inspect", Result: docker.MockResult{ExitCode: 0}},
			// All IsRunning checks → true (agent running, proxy running)
			{Name: "docker", ArgPat: "State.Running", Result: docker.MockResult{Stdout: "true\n", ExitCode: 0}},
		},
	}
	var out bytes.Buffer

	exitCode := RunCommand(mock, config.Defaults(), RunOpts{Detach: true, Out: &out}, testGetenv())
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if hasInteractiveClaude(mock) {
		t.Fatal("--detach must not attach an interactive claude session")
	}
	for _, call := range mock.Calls {
		args := strings.Join(call.Args, " ")
		if strings.Contains(args, "create --name") {
			t.Fatal("should not create container when already running")
		}
		if call.Name == "security" {
			t.Fatal("should not provision credentials when already running")
		}
	}
	if got := strings.TrimSpace(out.String()); got != expectedContainerName() {
		t.Fatalf("expected container name %q on stdout, got %q", expectedContainerName(), got)
	}
}
