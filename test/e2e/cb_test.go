package e2e

import (
	"strings"
	"testing"
)

// Tests run sequentially — Docker state is shared across tests.
// Order matters: run → reuse → shell → list → claude auth → proxy → destroy.

func TestHelp(t *testing.T) {
	stdout, _, exitCode := cb("--help")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
	if !strings.Contains(strings.ToLower(stdout), "claudebox") {
		t.Fatalf("expected stdout to contain 'claudebox', got:\n%s", stdout)
	}
}

func TestRunCreatesContainer(t *testing.T) {
	// cb run without a TTY will fail to attach but should still create the container.
	// We pass a dummy message so it tries non-interactive mode if available,
	// but we don't care about the exit code here — only that the container exists.
	cb("run")

	containers := managedContainers(t)
	if len(containers) == 0 {
		t.Fatal("expected at least 1 managed container after 'cb run', got 0")
	}

	name := containers[0]

	// Verify ~/.claude was copied into the container
	out, err := dockerCmd("exec", name, "test", "-d", "/home/agent/.claude")
	if err != nil {
		t.Fatalf("~/.claude not found in container: %v (output: %s)", err, out)
	}

	// Verify credentials were provisioned
	out, err = dockerCmd("exec", name, "test", "-f", "/home/agent/.claude/.credentials.json")
	if err != nil {
		t.Fatalf("credentials not found in container: %v (output: %s)", err, out)
	}
}

func TestRunReusesContainer(t *testing.T) {
	// Run again — should reuse existing container, not create a new one.
	cb("run")

	containers := managedContainers(t)
	if len(containers) != 1 {
		t.Fatalf("expected exactly 1 managed container (reuse), got %d: %v", len(containers), containers)
	}
}

func TestShellWorks(t *testing.T) {
	name := ensureContainer(t)

	out, err := dockerCmd("exec", name, "echo", "hello")
	if err != nil {
		t.Fatalf("docker exec echo failed: %v", err)
	}
	if strings.TrimSpace(out) != "hello" {
		t.Fatalf("expected 'hello', got %q", out)
	}
}

func TestList(t *testing.T) {
	name := ensureContainer(t)

	stdout, _, exitCode := cb("list")
	if exitCode != 0 {
		t.Fatalf("expected exit 0 for 'cb list', got %d", exitCode)
	}

	// The list output should contain the container name
	if !strings.Contains(stdout, name) {
		t.Fatalf("expected list output to contain %q, got:\n%s", name, stdout)
	}
}

func TestClaudeAuthenticated(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Claude API call in short mode")
	}

	name := ensureContainer(t)

	// Actually invoke claude inside the container — proves keychain cred extraction works e2e.
	out, err := dockerCmd("exec", name, "claude", "--print", "say hello")
	if err != nil {
		t.Fatalf("claude --print failed: %v (output: %s)", err, out)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("expected non-empty output from claude --print")
	}
	t.Logf("claude response: %s", out)
}

func TestProxyRunning(t *testing.T) {
	name := ensureContainer(t)

	// Verify the socket proxy container is running
	out, err := dockerCmd("inspect", "-f", "{{.State.Running}}", "claudebox-socket-proxy")
	if err != nil {
		t.Fatalf("socket proxy not found: %v", err)
	}
	if strings.TrimSpace(out) != "true" {
		t.Fatalf("expected socket proxy running=true, got %q", out)
	}

	// Verify connectivity from inside a managed container
	out, err = dockerCmd("exec", name, "curl", "-sf", "http://claudebox-socket-proxy:2375/_ping")
	if err != nil {
		t.Fatalf("proxy ping failed: %v (output: %s)", err, out)
	}
	if !strings.Contains(out, "OK") {
		t.Fatalf("expected 'OK' from proxy ping, got %q", out)
	}
}

func TestDestroy(t *testing.T) {
	_, _, exitCode := cb("destroy")
	if exitCode != 0 {
		t.Fatalf("expected exit 0 for 'cb destroy', got %d", exitCode)
	}

	containers := managedContainersAll(t)
	if len(containers) > 0 {
		t.Fatalf("expected no managed containers after destroy, got: %v", containers)
	}
}
