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
