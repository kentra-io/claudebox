package docker

import (
	"fmt"
	"strings"
	"time"
)

const proxyContainerName = "claudebox-socket-proxy"
const proxyImageName = "claudebox-socket-proxy:latest"

// EnsureSocketProxy ensures the socket proxy container is running.
func EnsureSocketProxy(cmd Commander, networkName string) error {
	// Check if already running
	if IsRunning(cmd, proxyContainerName) {
		return nil
	}

	// Remove stopped instance if it exists
	cmd.Run("docker", "rm", "-f", proxyContainerName)

	args := []string{
		"run", "-d",
		"--name", proxyContainerName,
		"--network", networkName,
		"--restart", "unless-stopped",
		"-v", "/var/run/docker.sock:/var/run/docker.sock:ro",
		proxyImageName,
		"-listenip", "0.0.0.0",
		"-allowfrom", "0.0.0.0/0",
		"-allowGET", `/(v[\d.]+/)?(containers|images|networks|volumes|exec|version|info|_ping).*`,
		"-allowPOST", `/(v[\d.]+/)?(containers|images|networks|volumes|build|exec).*`,
		"-allowPUT", `/(v[\d.]+/)?containers/[^/]+/archive.*`,
		"-allowDELETE", `/(v[\d.]+/)?(containers|images|networks|volumes).*`,
		"-allowHEAD", `/(v[\d.]+/)?(containers|images|networks|volumes|exec|version|_ping).*`,
		"-blockunsafe",
		"-droppublishports",
		"-rewritecontainernames",
		"-worktreevisibility",
		"-loglevel", "WARN",
	}

	_, stderr, exitCode, err := cmd.Run("docker", args...)
	if err != nil {
		return fmt.Errorf("proxy start failed: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("proxy start exited %d: %s", exitCode, stderr)
	}

	// Wait for proxy to be ready
	time.Sleep(1 * time.Second)

	if !IsRunning(cmd, proxyContainerName) {
		// Get logs for debugging
		logs, _, _, _ := cmd.Run("docker", "logs", proxyContainerName)
		return fmt.Errorf("socket proxy failed to start. Logs:\n%s", strings.TrimSpace(logs))
	}

	return nil
}
