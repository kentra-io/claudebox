package cmd

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
)

// writeChdirHint writes the target directory to a temp file keyed by the parent
// shell's PID. The shell wrapper function (from `cb completion`) reads this file
// after cb exits and cd's into the directory. This is the only portable way for
// a child process to change the parent shell's working directory.
func writeChdirHint(dir string) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("cb-chdir-%d", os.Getppid()))
	// Best-effort: shell wrapper reads this to cd into the worktree
	_ = os.WriteFile(path, []byte(dir), 0600)
}

// gitRoot returns the git repository root, or prints an error and returns exit code 1.
func gitRoot(cmd docker.Commander) (string, int) {
	stdout, _, exitCode, err := cmd.Run("git", "rev-parse", "--show-toplevel")
	if err != nil || exitCode != 0 {
		fmt.Fprintln(os.Stderr, "Failed to find git root. Are you in a git repository?")
		return "", 1
	}
	return strings.TrimSpace(stdout), 0
}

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
	case "prune":
		return worktreePrune(cmd)
	default:
		if action == "" {
			fmt.Fprintln(os.Stderr, "Usage: cb worktree <create|ls|merge|rm|prune> [branch]")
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

	root, exitCode := gitRoot(cmd)
	if exitCode != 0 {
		return exitCode
	}
	worktreePath := filepath.Join(root, ".worktrees", branch)

	fmt.Printf("Creating worktree at %s on branch %s...\n", worktreePath, branch)

	_, stderr, exitCode, err := cmd.Run("git", "-C", root, "worktree", "add", worktreePath, "-b", branch)
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "Failed to create worktree: %s\n", stderr)
		return 1
	}

	fmt.Printf("Worktree created: %s\n", worktreePath)
	writeChdirHint(worktreePath)

	if err := os.Chdir(worktreePath); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to enter worktree: %v\n", err)
		return 1
	}

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: config load: %v\n", err)
		cfg = config.Defaults()
	}

	return RunCommand(cmd, cfg, RunOpts{})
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

	root, exitCode := gitRoot(cmd)
	if exitCode != 0 {
		return exitCode
	}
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

// worktreePrune removes all worktrees whose branches are merged into HEAD.
func worktreePrune(cmd docker.Commander) int {
	root, exitCode := gitRoot(cmd)
	if exitCode != 0 {
		return exitCode
	}
	worktreesDir := filepath.Join(root, ".worktrees")

	// Get merged branches
	mergedOut, _, exitCode, err := cmd.Run("git", "branch", "--merged", "HEAD")
	if err != nil || exitCode != 0 {
		fmt.Fprintln(os.Stderr, "Failed to list merged branches.")
		return 1
	}
	merged := map[string]bool{}
	for _, line := range strings.Split(mergedOut, "\n") {
		name := strings.TrimSpace(line)
		name = strings.TrimPrefix(name, "* ")
		name = strings.TrimPrefix(name, "+ ")
		name = strings.TrimSpace(name)
		if name != "" {
			merged[name] = true
		}
	}

	// Get worktrees via porcelain output
	listOut, _, exitCode, err := cmd.Run("git", "worktree", "list", "--porcelain")
	if err != nil || exitCode != 0 {
		fmt.Fprintln(os.Stderr, "Failed to list worktrees.")
		return 1
	}

	// Parse porcelain: blocks separated by blank lines
	// Each block has lines like "worktree /path", "HEAD abc", "branch refs/heads/name"
	type wtEntry struct {
		path   string
		branch string
	}
	var worktrees []wtEntry
	var current wtEntry
	for _, line := range strings.Split(listOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			if current.path != "" {
				worktrees = append(worktrees, current)
			}
			current = wtEntry{}
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			current.path = strings.TrimPrefix(line, "worktree ")
		} else if strings.HasPrefix(line, "branch ") {
			ref := strings.TrimPrefix(line, "branch ")
			current.branch = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	if current.path != "" {
		worktrees = append(worktrees, current)
	}

	pruned := 0
	for _, wt := range worktrees {
		// Only consider worktrees under .worktrees/
		if !strings.HasPrefix(wt.path, worktreesDir+string(filepath.Separator)) {
			continue
		}
		if wt.branch == "" || !merged[wt.branch] {
			continue
		}

		fmt.Printf("Pruning merged worktree: %s (branch %s)\n", wt.path, wt.branch)

		_, stderr, exitCode, err := cmd.Run("git", "worktree", "remove", wt.path, "--force")
		if err != nil || exitCode != 0 {
			fmt.Fprintf(os.Stderr, "Failed to remove worktree %s: %s\n", wt.path, stderr)
			continue
		}

		_, stderr, exitCode, err = cmd.Run("git", "branch", "-d", wt.branch)
		if err != nil || exitCode != 0 {
			fmt.Fprintf(os.Stderr, "Failed to delete branch %s: %s\n", wt.branch, stderr)
			continue
		}

		pruned++
	}

	if pruned == 0 {
		fmt.Println("No merged worktrees to prune.")
	} else {
		fmt.Printf("Pruned %d worktree(s).\n", pruned)
	}
	return 0
}
