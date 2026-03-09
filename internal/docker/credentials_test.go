package docker

import (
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
