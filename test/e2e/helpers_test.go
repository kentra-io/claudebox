package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	cbPath        string
	claudeboxRoot string
)

func TestMain(m *testing.M) {
	// Resolve claudebox root (we're in claudebox/test/e2e/)
	var err error
	claudeboxRoot, err = filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to resolve claudebox root: %v\n", err)
		os.Exit(1)
	}

	// Build the Go binary
	cbPath = filepath.Join(os.TempDir(), "cb-e2e-test")
	fmt.Println("==> Building claudebox CLI (Go)...")
	build := exec.Command("go", "build", "-o", cbPath, ".")
	build.Dir = claudeboxRoot
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to build CLI: %v\n", err)
		os.Exit(1)
	}

	// Verify base Docker images exist (proxy + agent).
	// These must be pre-built via `make images` — we don't build them here
	// because the claudebox root has .claudebox/Dockerfile which causes
	// `cb build` to build the project image, and building directly with
	// `docker build` would produce host-arch images instead of amd64.
	fmt.Println("==> Checking base Docker images...")
	for _, img := range []string{"claudebox-socket-proxy:latest", "claudebox-agent:latest"} {
		check := exec.Command("docker", "image", "inspect", img)
		if err := check.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "base image %s not found — run 'make images' first\n", img)
			os.Exit(1)
		}
		fmt.Printf("  %s: OK\n", img)
	}

	// Clean up before tests
	fmt.Println("==> Cleaning up before tests...")
	cleanup()

	code := m.Run()

	// Clean up after tests
	fmt.Println("==> Cleaning up after tests...")
	cleanup()

	// Remove test binary
	os.Remove(cbPath)

	os.Exit(code)
}

// cb runs the claudebox CLI with the given arguments.
// It sets CWD to the repo root (SwarmHQ) so the container name is deterministic.
func cb(args ...string) (stdout, stderr string, exitCode int) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		return "", fmt.Sprintf("failed to resolve repo root: %v", err), 1
	}

	cmd := exec.Command(cbPath, args...)
	cmd.Dir = repoRoot

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	// Ensure no TTY allocation
	cmd.Stdin = nil

	runErr := cmd.Run()
	exitCode = 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	return outBuf.String(), errBuf.String(), exitCode
}

// dockerCmd runs a docker command and returns stdout and any error.
// An optional timeout can be provided; defaults to 30s.
func dockerCmd(args ...string) (string, error) {
	return dockerCmdTimeout(30*time.Second, args...)
}

// dockerCmdTimeout runs a docker command with an explicit timeout.
func dockerCmdTimeout(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return outBuf.String(), fmt.Errorf("timed out after %s: %s", timeout, errBuf.String())
		}
		return outBuf.String(), fmt.Errorf("%v: %s", err, errBuf.String())
	}
	return strings.TrimSpace(outBuf.String()), nil
}

// cleanup destroys all claudebox containers, the proxy, and the network.
func cleanup() {
	// Remove all managed containers
	out, err := dockerCmd("ps", "-aq", "--filter", "label=claudebox.managed=true")
	if err == nil && out != "" {
		ids := strings.Fields(out)
		args := append([]string{"rm", "-f"}, ids...)
		dockerCmd(args...)
	}

	// Remove the socket proxy
	dockerCmd("rm", "-f", "claudebox-socket-proxy")

	// Remove the network (ignore errors if it doesn't exist)
	dockerCmd("network", "rm", "claudebox-net")
}

// managedContainers returns the names of all running claudebox-managed containers.
func managedContainers(t *testing.T) []string {
	t.Helper()
	out, err := dockerCmd("ps", "--filter", "label=claudebox.managed=true", "--format", "{{.Names}}")
	if err != nil {
		t.Fatalf("failed to list managed containers: %v", err)
	}
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// ensureContainer ensures at least one managed container is running, creating one via `cb run` if needed.
// Returns the name of the first managed container.
func ensureContainer(t *testing.T) string {
	t.Helper()
	containers := managedContainers(t)
	if len(containers) > 0 {
		return containers[0]
	}
	// No container running — create one
	t.Log("no managed container found, running 'cb run' to create one")
	cb("run")
	containers = managedContainers(t)
	if len(containers) == 0 {
		t.Fatal("'cb run' did not create a managed container")
	}
	return containers[0]
}

// managedContainersAll returns names of all claudebox-managed containers (including stopped).
func managedContainersAll(t *testing.T) []string {
	t.Helper()
	out, err := dockerCmd("ps", "-a", "--filter", "label=claudebox.managed=true", "--format", "{{.Names}}")
	if err != nil {
		t.Fatalf("failed to list managed containers: %v", err)
	}
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// cbFrom runs the claudebox CLI with CWD set to the given directory.
// Used by example tests that need cb to pick up a specific claudebox.yaml.
func cbFrom(dir string, args ...string) (stdout, stderr string, exitCode int) {
	cmd := exec.Command(cbPath, args...)
	cmd.Dir = dir
	cmd.Stdin = nil

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	exitCode = 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	return outBuf.String(), errBuf.String(), exitCode
}

// containerForDir returns the name of the managed container whose project-path label
// matches the given directory. Returns empty string if not found.
func containerForDir(t *testing.T, dir string) string {
	t.Helper()
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("failed to resolve dir %q: %v", dir, err)
	}
	out, err := dockerCmd("ps", "--filter", "label=claudebox.project-path="+absDir, "--format", "{{.Names}}")
	if err != nil {
		t.Fatalf("failed to find container for dir %q: %v", dir, err)
	}
	return strings.TrimSpace(out)
}
