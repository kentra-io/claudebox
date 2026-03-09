package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/swarmhq/claudebox/internal/docker"
)

// BuildCommand builds the proxy and agent Docker images.
// claudeboxRoot is the root directory of the claudebox project.
func BuildCommand(cmd docker.Commander, claudeboxRoot string) int {
	// Build socket proxy image
	proxyDir := filepath.Join(claudeboxRoot, "proxy")
	proxyDockerfile := filepath.Join(proxyDir, "Dockerfile")
	if _, err := os.Stat(proxyDockerfile); err == nil {
		if err := docker.BuildImage(cmd, proxyDir, proxyDockerfile, "claudebox-socket-proxy:latest"); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(os.Stderr, "Proxy Dockerfile not found at %s, skipping.\n", proxyDockerfile)
	}

	// Build agent image
	containerDir := filepath.Join(claudeboxRoot, "container")
	agentDockerfile := filepath.Join(containerDir, "Dockerfile")
	if _, err := os.Stat(agentDockerfile); err == nil {
		if err := docker.BuildImage(cmd, containerDir, agentDockerfile, "claudebox-agent:latest"); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(os.Stderr, "Agent Dockerfile not found at %s, skipping.\n", agentDockerfile)
	}

	fmt.Println("Build complete.")
	return 0
}
