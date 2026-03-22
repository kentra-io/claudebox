package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

// BuildCommand builds the proxy and agent Docker images.
// claudeboxRoot is the root directory of the claudebox project.
func BuildCommand(cmd docker.Commander, claudeboxRoot string) int {
	if err := buildImageIfExists(cmd, claudeboxRoot, "proxy", "claudebox-socket-proxy:latest"); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	if err := buildImageIfExists(cmd, claudeboxRoot, "container", "claudebox-agent:latest"); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Println("Build complete.")
	return 0
}

// BuildProjectImageCommand builds a project-specific Docker image from .claudebox/Dockerfile.
// It first verifies that base images (claudebox-agent, claudebox-socket-proxy) are present,
// since the project Dockerfile typically inherits FROM claudebox-agent:latest.
func BuildProjectImageCommand(cmd docker.Commander, projectRoot string) int {
	for _, base := range []string{"claudebox-agent:latest", "claudebox-socket-proxy:latest"} {
		if err := docker.EnsureImage(cmd, base); err != nil {
			fmt.Fprintf(os.Stderr, "Base %s\nRun 'make install' in the claudebox repo to build base images.\n", err)
			return 1
		}
	}
	imageName := naming.ProjectImageName(projectRoot)
	dockerfile := filepath.Join(projectRoot, ".claudebox", "Dockerfile")
	if err := docker.BuildImage(cmd, projectRoot, dockerfile, imageName); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Println("Build complete.")
	return 0
}

func buildImageIfExists(cmd docker.Commander, root, subdir, tag string) error {
	dir := filepath.Join(root, subdir)
	dockerfile := filepath.Join(dir, "Dockerfile")
	if _, err := os.Stat(dockerfile); err != nil {
		fmt.Fprintf(os.Stderr, "%s Dockerfile not found at %s, skipping.\n", subdir, dockerfile)
		return nil
	}
	return docker.BuildImage(cmd, dir, dockerfile, tag)
}
