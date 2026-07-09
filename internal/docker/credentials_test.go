package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvisionKeychainCredentials(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"test-token-123"}}`

	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(mock.Calls))
	}

	// Verify keychain extraction
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}

	// Verify credentials write
	credCall := mock.Calls[1]
	if credCall.Input != credJSON {
		t.Fatalf("credentials input mismatch: %q", credCall.Input)
	}
	args := strings.Join(credCall.Args, " ")
	if !strings.Contains(args, ".credentials.json") {
		t.Fatalf("should write .credentials.json: %s", args)
	}

	// Verify .claude.json write
	onboardCall := mock.Calls[2]
	if !strings.Contains(onboardCall.Input, "hasCompletedOnboarding") {
		t.Fatalf("should write onboarding JSON: %q", onboardCall.Input)
	}
	// Regression: must opt out of Opus 4.7 launch-effort pin, otherwise fresh
	// containers force xhigh and ignore settings.json's effortLevel.
	if !strings.Contains(onboardCall.Input, `"unpinOpus47LaunchEffort": true`) {
		t.Fatalf("should set unpinOpus47LaunchEffort: %q", onboardCall.Input)
	}
}

func TestProvisionKeychainInvalidJSON(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "not-json", ExitCode: 0},
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestProvisionKeychainMissingToken(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: `{"claudeAiOauth":{}}`, ExitCode: 0},
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err == nil {
		t.Fatal("expected error for missing accessToken")
	}
	if !strings.Contains(err.Error(), "accessToken") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestProvisionKeychainExpiredToken(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"test-token-123","expiresAt":"2020-01-01T00:00:00Z"}}`
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: credJSON, ExitCode: 0},
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err == nil {
		t.Fatal("expected error for expired token")
	}
	if !strings.Contains(err.Error(), "expired") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestProvisionKeychainValidExpiry(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"test-token-123","expiresAt":"2099-01-01T00:00:00Z"}}`
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(mock.Calls))
	}
}

func TestProvisionKeychainExtractionFails(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1},
		},
	}

	err := ProvisionKeychainCredentials(mock, "test-container")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Keychain") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestCopyClaudeDirHappyPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	// Create ~/.claude directory so CopyClaudeDir actually tries to copy
	claudeDir := filepath.Join(dir, ".claude")
	os.MkdirAll(claudeDir, 0o755)
	os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{}`), 0o644)

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // tar | docker exec
			{ExitCode: 0}, // sed settings.json
		},
	}

	err := CopyClaudeDir(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.Calls))
	}
	// First call should be tar via sh -c
	if mock.Calls[0].Name != "sh" {
		t.Fatalf("first call should be sh, got %q", mock.Calls[0].Name)
	}
	// Second call should be docker exec sed
	if mock.Calls[1].Name != "docker" {
		t.Fatalf("second call should be docker, got %q", mock.Calls[1].Name)
	}
	args := strings.Join(mock.Calls[1].Args, " ")
	if !strings.Contains(args, "sed") {
		t.Fatalf("second call should run sed: %s", args)
	}
}

func TestCopyClaudeDirTarFail(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	claudeDir := filepath.Join(dir, ".claude")
	os.MkdirAll(claudeDir, 0o755)

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1, Stderr: "tar error"}, // tar fails
		},
	}

	err := CopyClaudeDir(mock, "test-container")
	if err == nil {
		t.Fatal("expected error for tar failure")
	}
	if !strings.Contains(err.Error(), "exited 1") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestSedEscape(t *testing.T) {
	tests := []struct {
		input, want string
	}{
		{"/Users/alice", "/Users/alice"},
		{"/home/user.name", `/home/user\.name`},
		{`/home/user\dir`, `/home/user\\dir`},
		{"/home/user|root", `/home/user\|root`},
		{"/home/$user", `/home/\$user`},
		{"/home/user*", `/home/user\*`},
		{"/home/[user]", `/home/\[user]`},
		{"/home/^user", `/home/\^user`},
	}
	for _, tt := range tests {
		got := sedEscape(tt.input)
		if got != tt.want {
			t.Errorf("sedEscape(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestCopyClaudeDirSpecialCharsInHome(t *testing.T) {
	dir := t.TempDir()
	// Create a subdirectory with sed metacharacters
	specialHome := filepath.Join(dir, "user.name")
	os.MkdirAll(specialHome, 0o755)
	t.Setenv("HOME", specialHome)

	claudeDir := filepath.Join(specialHome, ".claude")
	os.MkdirAll(claudeDir, 0o755)
	os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{}`), 0o644)

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // sh -c tar
			{ExitCode: 0}, // docker exec sed
		},
	}

	err := CopyClaudeDir(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}

	// Verify the sed pattern escapes the dot
	sedArgs := strings.Join(mock.Calls[1].Args, " ")
	if !strings.Contains(sedArgs, `user\.name`) {
		t.Fatalf("sed pattern should escape dot in home path: %s", sedArgs)
	}
}

func TestCopyClaudeDirNoDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	// No ~/.claude directory → noop

	mock := &MockCommander{}
	err := CopyClaudeDir(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestInjectIdleNotificationHookSuccess(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker exec sh -c
		},
	}

	err := InjectIdleNotificationHook(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "docker" {
		t.Fatalf("expected docker call, got %q", mock.Calls[0].Name)
	}
}

func TestInjectIdleNotificationHookFail(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1, Stderr: "jq not found"},
		},
	}

	err := InjectIdleNotificationHook(mock, "test-container")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "idle notification") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestMCPProvisionerNoFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	mock := &MockCommander{}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestMCPProvisionerMalformedJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestMCPProvisionerNoMCPServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	data := []byte(`{"hasCompletedOnboarding": true}`)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestMCPProvisionerNoProjectEntry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	data := []byte(`{"mcpServers": {"/other/project": {"cmd": "npx"}}}`)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestMCPProvisionerWrites(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	data := []byte(`{"mcpServers": {"/my/project": {"cmd": "npx", "args": ["-y", "my-mcp"]}}}`)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker exec write ~/.claude.json
		},
	}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	input := mock.Calls[0].Input
	if !strings.Contains(input, "mcpServers") {
		t.Errorf("input should contain mcpServers: %s", input)
	}
	if !strings.Contains(input, "hasCompletedOnboarding") {
		t.Errorf("input should contain hasCompletedOnboarding: %s", input)
	}
	if !strings.Contains(input, "/my/project") {
		t.Errorf("input should contain /my/project: %s", input)
	}
	// Regression: MCP write must preserve the Opus 4.7 launch-effort opt-out
	// (it runs after CredentialsProvisioner and would otherwise clobber it).
	if !strings.Contains(input, `"unpinOpus47LaunchEffort": true`) {
		t.Errorf("input should contain unpinOpus47LaunchEffort: %s", input)
	}
}

func TestMCPProvisionerWriteFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	data := []byte(`{"mcpServers": {"/my/project": {"cmd": "npx"}}}`)
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1, Stderr: "oops"}, // docker exec write fails
		},
	}
	p := &MCPProvisioner{Cmd: mock, ProjectPath: "/my/project"}
	err := p.Provision("c")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "oops") {
		t.Fatalf("error should contain 'oops': %v", err)
	}
}

func TestClaudeDirProvisionerDelegates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir) // no ~/.claude in tmpdir

	mock := &MockCommander{}
	p := &ClaudeDirProvisioner{Cmd: mock}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls, got %d", len(mock.Calls))
	}
}

func TestGitIdentityProvisionerBothSet(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "Alice\n", ExitCode: 0},             // git config --global user.name
			{ExitCode: 0},                                // docker exec git config user.name
			{Stdout: "alice@example.com\n", ExitCode: 0}, // git config --global user.email
			{ExitCode: 0},                                // docker exec git config user.email
		},
	}

	p := &GitIdentityProvisioner{Cmd: mock}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 4 {
		t.Fatalf("expected 4 calls, got %d", len(mock.Calls))
	}

	// Verify user.name was read then written
	if mock.Calls[0].Name != "git" {
		t.Fatalf("call 0 should be git, got %q", mock.Calls[0].Name)
	}
	nameArgs := strings.Join(mock.Calls[1].Args, " ")
	if !strings.Contains(nameArgs, "user.name") || !strings.Contains(nameArgs, "Alice") {
		t.Fatalf("call 1 should set user.name to Alice: %s", nameArgs)
	}

	// Verify user.email was read then written
	emailArgs := strings.Join(mock.Calls[3].Args, " ")
	if !strings.Contains(emailArgs, "user.email") || !strings.Contains(emailArgs, "alice@example.com") {
		t.Fatalf("call 3 should set user.email: %s", emailArgs)
	}
}

func TestGitIdentityProvisionerNoneSet(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1}, // git config --global user.name (not set)
			{ExitCode: 1}, // git config --global user.email (not set)
		},
	}

	p := &GitIdentityProvisioner{Cmd: mock}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	// Only the two read calls, no writes
	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.Calls))
	}
}

func TestGitIdentityProvisionerPartialSet(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: "Alice\n", ExitCode: 0}, // user.name exists
			{ExitCode: 0},                    // docker exec set user.name
			{ExitCode: 1},                    // user.email not set
		},
	}

	p := &GitIdentityProvisioner{Cmd: mock}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(mock.Calls))
	}
}

func TestCredentialsProvisionerDelegates(t *testing.T) {
	credJSON := `{"claudeAiOauth":{"accessToken":"test-token-123"}}`
	mock := &MockCommander{
		Results: []MockResult{
			{Stdout: credJSON, ExitCode: 0}, // security find-generic-password
			{ExitCode: 0},                   // docker exec (credentials.json)
			{ExitCode: 0},                   // docker exec (.claude.json)
		},
	}

	p := &CredentialsProvisioner{Cmd: mock}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[0].Name != "security" {
		t.Fatalf("first call should be security, got %q", mock.Calls[0].Name)
	}
}

// --- claude_dir_source provisioning (CopyClaudeDirFrom) ---

func TestCopyClaudeDirFrom(t *testing.T) {
	source := filepath.Join(t.TempDir(), ".agent-claude")
	if err := os.MkdirAll(filepath.Join(source, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 0}}, // sh -c copy
	}

	if err := CopyClaudeDirFrom(mock, "claudebox-abc123", source); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	call := mock.Calls[0]
	if call.Name != "sh" {
		t.Fatalf("expected sh copy call, got %q", call.Name)
	}
	args := strings.Join(call.Args, " ")
	// The source dir and container name are passed as positional args (injection-safe).
	if !strings.Contains(args, source) {
		t.Errorf("copy should reference the source dir: %s", args)
	}
	if !strings.Contains(args, "claudebox-abc123") {
		t.Errorf("copy should reference the container: %s", args)
	}
	// Lands as /home/agent/.claude in the container.
	if !strings.Contains(args, "/home/agent/.claude") {
		t.Errorf("copy should target /home/agent/.claude: %s", args)
	}
}

func TestCopyClaudeDirFromMissingSource(t *testing.T) {
	mock := &MockCommander{}
	err := CopyClaudeDirFrom(mock, "c", "/nonexistent/.agent-claude")
	if err == nil {
		t.Fatal("expected error for missing source dir")
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("should not shell out for a missing source, got %d calls", len(mock.Calls))
	}
}

func TestClaudeDirSourceProvisionerDelegates(t *testing.T) {
	source := filepath.Join(t.TempDir(), ".agent-claude")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	mock := &MockCommander{Results: []MockResult{{ExitCode: 0}}}
	p := &ClaudeDirSourceProvisioner{Cmd: mock, SourceDir: source}
	if err := p.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 || mock.Calls[0].Name != "sh" {
		t.Fatalf("expected one sh copy call, got %+v", mock.Calls)
	}
}

// --- file-based credential injection (ProvisionFileCredentials) ---

func TestProvisionFileCredentials(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, ".credentials.json")
	credJSON := `{"claudeAiOauth":{"accessToken":"tok","expiresAt":"2999-01-01T00:00:00Z"}}`
	if err := os.WriteFile(credPath, []byte(credJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker exec -i inject .credentials.json
			{ExitCode: 0}, // docker exec -i write .claude.json
		},
	}

	if err := ProvisionFileCredentials(mock, "claudebox-abc123", credPath); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.Calls))
	}
	// The credential blob is piped as stdin into the container path only.
	credCall := mock.Calls[0]
	if credCall.Input != credJSON {
		t.Fatalf("credentials input mismatch: %q", credCall.Input)
	}
	args := strings.Join(credCall.Args, " ")
	if !strings.Contains(args, "/home/agent/.claude/.credentials.json") {
		t.Fatalf("should target the container credentials path: %s", args)
	}
	onboard := strings.Join(mock.Calls[1].Args, " ")
	if !strings.Contains(onboard, ".claude.json") {
		t.Fatalf("should write .claude.json onboarding marker: %s", onboard)
	}
}

func TestProvisionFileCredentialsMissingFile(t *testing.T) {
	mock := &MockCommander{}
	err := ProvisionFileCredentials(mock, "c", "/nonexistent/.credentials.json")
	if err == nil {
		t.Fatal("expected error for missing credentials file")
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("should not inject anything when the file is missing, got %d calls", len(mock.Calls))
	}
}

func TestProvisionFileCredentialsInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, ".credentials.json")
	if err := os.WriteFile(credPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	mock := &MockCommander{}
	err := ProvisionFileCredentials(mock, "c", credPath)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("expected JSON validation error, got: %v", err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("should not inject invalid credentials, got %d calls", len(mock.Calls))
	}
}

func TestProvisionFileCredentialsExpired(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, ".credentials.json")
	credJSON := `{"claudeAiOauth":{"accessToken":"tok","expiresAt":"2000-01-01T00:00:00Z"}}`
	if err := os.WriteFile(credPath, []byte(credJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	mock := &MockCommander{}
	err := ProvisionFileCredentials(mock, "c", credPath)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected expired-token error, got: %v", err)
	}
}
