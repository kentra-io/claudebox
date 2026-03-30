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
		"--memory", "256m",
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

	if err := runDocker(cmd, args...); err != nil {
		return err
	}

	// Poll until the proxy is ready (up to 5s)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if IsRunning(cmd, proxyContainerName) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	logs, _, _, _ := cmd.Run("docker", "logs", proxyContainerName)
	return fmt.Errorf("socket proxy failed to start. Logs:\n%s", strings.TrimSpace(logs))
}
