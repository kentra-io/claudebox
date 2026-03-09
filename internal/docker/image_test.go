package docker

import (
	"strings"
	"testing"
)

func TestEnsureImageExists(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 0}},
	}
	err := EnsureImage(mock, "claudebox-agent:latest")
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnsureImageMissing(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 1}},
	}
	err := EnsureImage(mock, "claudebox-agent:latest")
	if err == nil {
		t.Fatal("expected error for missing image")
	}
	if !strings.Contains(err.Error(), "cb build") {
		t.Fatalf("error should mention 'cb build': %v", err)
	}
}

func TestBuildImageArgs(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 0}},
	}
	err := BuildImage(mock, "/ctx", "/ctx/Dockerfile", "my-image:latest")
	if err != nil {
		t.Fatal(err)
	}

	call := mock.Calls[0]
	args := strings.Join(call.Args, " ")
	if !strings.Contains(args, "-t my-image:latest") {
		t.Fatalf("missing tag in args: %s", args)
	}
	if !strings.Contains(args, "-f /ctx/Dockerfile") {
		t.Fatalf("missing dockerfile in args: %s", args)
	}
}
