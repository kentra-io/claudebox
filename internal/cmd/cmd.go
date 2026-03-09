package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/naming"
)

// currentContainerName returns the container name for the current working directory
// and worktree, printing an error to stderr on failure.
func currentContainerName() (string, error) {
	projectPath, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("cannot determine working directory: %w", err)
	}
	worktree := naming.DetectWorktree()
	return naming.ContainerName(projectPath, worktree), nil
}
