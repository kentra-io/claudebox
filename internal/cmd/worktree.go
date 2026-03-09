package cmd

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/swarmhq/claudebox/internal/config"
	"github.com/swarmhq/claudebox/internal/docker"
)

// WorktreeCommand dispatches worktree subcommands.
func WorktreeCommand(cmd docker.Commander, action, branch string) int {
	switch action {
	case "create":
		return worktreeCreate(cmd, branch)
	case "ls", "list":
		return worktreeLs(cmd)
	case "merge":
		return worktreeMerge(cmd, branch)
	case "rm", "remove":
		return worktreeRm(cmd, branch)
	default:
		if action == "" {
			fmt.Fprintln(os.Stderr, "Usage: cb worktree <create|ls|merge|rm> [branch]")
		} else {
			fmt.Fprintf(os.Stderr, "Unknown worktree action: %s\n", action)
		}
		return 1
	}
}

func worktreeCreate(cmd docker.Commander, branch string) int {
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

	root := strings.TrimSpace(stdout)
	worktreePath := filepath.Join(root, ".worktrees", branch)

	fmt.Printf("Creating worktree at %s on branch %s...\n", worktreePath, branch)

	_, stderr, exitCode, err := cmd.Run("git", "-C", root, "worktree", "add", worktreePath, "-b", branch)
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to create worktree: %s\n", stderr)
		return 1
	}

	fmt.Printf("Worktree created: %s\n", worktreePath)

	if err := os.Chdir(worktreePath); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to enter worktree: %v\n", err)
		return 1
	}

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: config load: %v\n", err)
		cfg = config.Defaults()
	}

	return RunCommand(cmd, cfg)
}

func worktreeLs(cmd docker.Commander) int {
	if err := cmd.RunPassthrough("git", "worktree", "list"); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to list worktrees: %v\n", err)
		return 1
	}
	return 0
}

func worktreeMerge(cmd docker.Commander, branch string) int {
	if branch == "" {
		fmt.Fprintln(os.Stderr, "Usage: cb worktree merge <branch>")
		return 1
	}
	fmt.Printf("Merging branch %s into current branch...\n", branch)
	if err := cmd.RunPassthrough("git", "merge", branch); err != nil {
		fmt.Fprintf(os.Stderr, "Merge failed: %v\n", err)
		return 1
	}
	return 0
}

func worktreeRm(cmd docker.Commander, branch string) int {
	if branch == "" {
		fmt.Fprintln(os.Stderr, "Usage: cb worktree rm <branch>")
		return 1
	}

	// Find git root
	stdout, _, exitCode, err := cmd.Run("git", "rev-parse", "--show-toplevel")
	if err != nil || exitCode != 0 {
		fmt.Fprintln(os.Stderr, "Failed to find git root. Are you in a git repository?")
		return 1
	}
	root := strings.TrimSpace(stdout)
	worktreePath := filepath.Join(root, ".worktrees", branch)

	// Check if branch is merged into HEAD
	mergedOut, _, exitCode, err := cmd.Run("git", "branch", "--merged", "HEAD")
	merged := false
	if err == nil && exitCode == 0 {
		merged = branchInMergedOutput(mergedOut, branch)
	}

	if !merged {
		fmt.Fprintf(os.Stderr, "Branch %s has not been merged into the current branch.\n", branch)
		fmt.Fprint(os.Stderr, "Remove anyway? [y/N]: ")
		response, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		response = strings.TrimSpace(strings.ToLower(response))
		if response != "y" {
			fmt.Println("Aborted.")
			return 0
		}
	}

	// Remove the worktree
	_, stderr, exitCode, err := cmd.Run("git", "worktree", "remove", worktreePath, "--force")
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to remove worktree: %s\n", stderr)
		return 1
	}

	// Delete the branch
	deleteFlag := "-d"
	if !merged {
		deleteFlag = "-D"
	}
	_, stderr, exitCode, err = cmd.Run("git", "branch", deleteFlag, branch)
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to delete branch: %s\n", stderr)
		return 1
	}

	fmt.Printf("Removed worktree and branch %s.\n", branch)
	return 0
}

// branchInMergedOutput checks if branch appears in `git branch --merged` output.
// Handles prefixes: "* " (current branch), "+ " (checked out in another worktree).
func branchInMergedOutput(output, branch string) bool {
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		name = strings.TrimPrefix(name, "* ")
		name = strings.TrimPrefix(name, "+ ")
		name = strings.TrimSpace(name)
		if name == branch {
			return true
		}
	}
	return false
}
