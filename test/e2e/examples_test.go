package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExampleDockerCompose(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping example test in short mode")
	}

	exampleDir := filepath.Join(claudeboxRoot, "examples", "docker-compose")

	// Create a claudebox container for this example.
	// cb run without a TTY will fail to attach but still creates the container.
	cbFrom(exampleDir, "run")

	name := containerForDir(t, exampleDir)
	if name == "" {
		t.Fatal("no container found for docker-compose example")
	}

	defer func() {
		// Tear down compose services inside the container
		dockerCmdTimeout(30*time.Second,
			"exec", "-w", exampleDir, name, "bash", "-c", "docker compose down -v")
		// Destroy the claudebox container
		cbFrom(exampleDir, "destroy")
	}()

	// Start compose services
	_, err := dockerCmdTimeout(2*time.Minute,
		"exec", "-w", exampleDir, name, "bash", "-c", "docker compose up -d")
	if err != nil {
		t.Fatalf("docker compose up failed: %v", err)
	}

	// Wait for postgres to be ready
	ready := false
	for i := 0; i < 30; i++ {
		_, err = dockerCmdTimeout(5*time.Second,
			"exec", "-w", exampleDir, name, "bash", "-c",
			"docker compose exec -T postgres pg_isready -U demo")
		if err == nil {
			ready = true
			break
		}
		time.Sleep(1 * time.Second)
	}
	if !ready {
		t.Fatal("postgres did not become ready within 30s")
	}

	// Connect agent container to compose networks
	_, err = dockerCmdTimeout(30*time.Second,
		"exec", name, "dcompose-bridge")
	if err != nil {
		t.Fatalf("dcompose-bridge failed: %v", err)
	}

	// Run the Node.js app
	appDir := filepath.Join(exampleDir, "app")
	out, err := dockerCmdTimeout(2*time.Minute,
		"exec", "-w", appDir, name, "bash", "-c", "npm install && node index.js")
	if err != nil {
		t.Fatalf("app execution failed: %v (output: %s)", err, out)
	}

	if !strings.Contains(out, "PostgreSQL: OK") {
		t.Errorf("expected 'PostgreSQL: OK' in output, got:\n%s", out)
	}
	if !strings.Contains(out, "Redis: OK") {
		t.Errorf("expected 'Redis: OK' in output, got:\n%s", out)
	}
}

func TestExampleTestcontainersSpringBoot(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping example test in short mode")
	}

	exampleDir := filepath.Join(claudeboxRoot, "examples", "testcontainers-spring-boot")

	// Build project image (adds JDK 21 from .claudebox/Dockerfile)
	_, stderr, exitCode := cbFrom(exampleDir, "build")
	if exitCode != 0 {
		t.Fatalf("cb build failed (exit %d): %s", exitCode, stderr)
	}

	// Create a claudebox container (auto-selects project image).
	// cb run without a TTY will fail to attach but still creates the container.
	cbFrom(exampleDir, "run")

	name := containerForDir(t, exampleDir)
	if name == "" {
		t.Fatal("no container found for testcontainers example")
	}

	defer func() {
		// Clean up any testcontainers-created containers visible to this agent
		dockerCmdTimeout(15*time.Second,
			"exec", name, "bash", "-c",
			"docker ps -aq | xargs -r docker rm -f 2>/dev/null || true")
		// Destroy the claudebox container
		cbFrom(exampleDir, "destroy")
	}()

	// Run Maven tests (downloads deps on first run — needs generous timeout)
	out, err := dockerCmdTimeout(10*time.Minute,
		"exec", "-w", exampleDir, name, "bash", "-c", "./mvnw test")
	if err != nil {
		t.Fatalf("mvnw test failed: %v (output: %s)", err, out)
	}

	if !strings.Contains(out, "BUILD SUCCESS") {
		t.Errorf("expected 'BUILD SUCCESS' in output, got:\n%s", out)
	}
}
