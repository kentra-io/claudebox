package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/docker"
)

// WorktreeCommand creates a git worktree.
func WorktreeCommand(cmd docker.Commander, action, branch string) int {
	if action != "create" {
		fmt.Fprintf(os.Stderr, "Unknown worktree action: %s. Only \"create\" is supported.\n", action)
		return 1
	}

	if branch == "" {
		fmt.Fprintln(os.Stderr, "Usage: cb worktree create <branch>")
		return 1
	}

	// Find git root
	stdout, _, exitCode, err := cmd.Run("git", "rev-parse", "--show-toplevel")
	if err != nil || exitCode != 0 {
		fmt.Fprintln(os.Stderr, "Failed to find git root. Are you in a git repository?")
		return 1
	}

	root := trimOutput(stdout)
	worktreePath := root + "/.worktrees/" + branch

	fmt.Printf("Creating worktree at %s on branch %s...\n", worktreePath, branch)

	_, stderr, exitCode, err := cmd.Run("git", "-C", root, "worktree", "add", worktreePath, "-b", branch)
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to create worktree: %s\n", stderr)
		return 1
	}

	fmt.Printf("Worktree created: %s\n", worktreePath)
	return 0
}

func trimOutput(s string) string {
	// Trim whitespace and newlines
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}
