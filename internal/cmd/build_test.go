package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

func TestBuildProjectImageCommand(t *testing.T) {
	tmp := t.TempDir()
	claudeboxDir := filepath.Join(tmp, ".claudebox")
	os.MkdirAll(claudeboxDir, 0o755)
	os.WriteFile(filepath.Join(claudeboxDir, "Dockerfile"), []byte("FROM claudebox-agent:latest"), 0o644)

	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0}, // image inspect claudebox-agent
			{ExitCode: 0}, // image inspect claudebox-socket-proxy
			{ExitCode: 0}, // docker build
		},
	}

	exitCode := BuildProjectImageCommand(mock, tmp, tmp)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if len(mock.Calls) != 3 {
		t.Fatalf("expected 3 calls (2 inspect + 1 build), got %d", len(mock.Calls))
	}

	// First two calls should be image inspects
	for i, base := range []string{"claudebox-agent:latest", "claudebox-socket-proxy:latest"} {
		args := strings.Join(mock.Calls[i].Args, " ")
		if !strings.Contains(args, "image inspect") || !strings.Contains(args, base) {
			t.Fatalf("call %d should inspect %s: %s", i, base, args)
		}
	}

	args := strings.Join(mock.Calls[2].Args, " ")
	expectedImage := naming.ProjectImageName(tmp)
	if !strings.Contains(args, expectedImage) {
		t.Fatalf("build call should use project image %q: %s", expectedImage, args)
	}
	if !strings.Contains(args, filepath.Join(claudeboxDir, "Dockerfile")) {
		t.Fatalf("build call should use .claudebox/Dockerfile: %s", args)
	}
}

func TestBuildProjectImageCommandSubdirectory(t *testing.T) {
	// When .claudebox/Dockerfile is in a subdirectory (e.g., examples/foo/),
	// dockerfileRoot differs from canonicalRoot. The Dockerfile should come
	// from dockerfileRoot, but the image name from canonicalRoot.
	canonicalRoot := t.TempDir()
	subdir := filepath.Join(canonicalRoot, "examples", "foo")
	claudeboxDir := filepath.Join(subdir, ".claudebox")
	os.MkdirAll(claudeboxDir, 0o755)
	os.WriteFile(filepath.Join(claudeboxDir, "Dockerfile"), []byte("FROM claudebox-agent:latest"), 0o644)

	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0}, // image inspect claudebox-agent
			{ExitCode: 0}, // image inspect claudebox-socket-proxy
			{ExitCode: 0}, // docker build
		},
	}

	exitCode := BuildProjectImageCommand(mock, subdir, canonicalRoot)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	buildArgs := strings.Join(mock.Calls[2].Args, " ")

	// Image name should be based on canonicalRoot
	expectedImage := naming.ProjectImageName(canonicalRoot)
	if !strings.Contains(buildArgs, expectedImage) {
		t.Fatalf("build should use canonical root for image name %q: %s", expectedImage, buildArgs)
	}

	// Dockerfile should come from subdir, not canonicalRoot
	expectedDockerfile := filepath.Join(subdir, ".claudebox", "Dockerfile")
	if !strings.Contains(buildArgs, expectedDockerfile) {
		t.Fatalf("build should use subdir Dockerfile %q: %s", expectedDockerfile, buildArgs)
	}
}

func TestBuildCommandPaths(t *testing.T) {
	// Create temp dirs with Dockerfiles
	tmp := t.TempDir()
	proxyDir := filepath.Join(tmp, "proxy")
	containerDir := filepath.Join(tmp, "container")
	os.MkdirAll(proxyDir, 0o755)
	os.MkdirAll(containerDir, 0o755)
	os.WriteFile(filepath.Join(proxyDir, "Dockerfile"), []byte("FROM scratch"), 0o644)
	os.WriteFile(filepath.Join(containerDir, "Dockerfile"), []byte("FROM scratch"), 0o644)

	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 0}, // build proxy
			{ExitCode: 0}, // build agent
		},
	}

	exitCode := BuildCommand(mock, tmp)
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 build calls, got %d", len(mock.Calls))
	}

	// Verify proxy build
	proxyArgs := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(proxyArgs, "claudebox-socket-proxy:latest") {
		t.Fatalf("proxy build should use correct tag: %s", proxyArgs)
	}

	// Verify agent build
	agentArgs := strings.Join(mock.Calls[1].Args, " ")
	if !strings.Contains(agentArgs, "claudebox-agent:latest") {
		t.Fatalf("agent build should use correct tag: %s", agentArgs)
	}
}
