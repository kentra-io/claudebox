package naming

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ContainerName returns the deterministic container name for a project+worktree.
// Format: claudebox-<sha256(projectPath:worktree)[:12]>
func ContainerName(projectPath string, worktree string) string {
	if worktree == "" {
		worktree = "main"
	}
	return "claudebox-" + computeHash(projectPath, worktree)
}

// ComposePrefix returns the Docker Compose project name prefix.
// Same algorithm as ContainerName.
func ComposePrefix(projectPath string, worktree string) string {
	if worktree == "" {
		worktree = "main"
	}
	return "claudebox-" + computeHash(projectPath, worktree)
}

func computeHash(projectPath, worktree string) string {
	input := projectPath + ":" + worktree
	h := sha256.Sum256([]byte(input))
	return fmt.Sprintf("%x", h)[:12]
}

// DetectWorktree determines the current worktree name.
// Returns "main" if not in a worktree or on error.
func DetectWorktree() string {
	return DetectWorktreeIn("")
}

// DetectWorktreeIn determines the worktree name for the given directory.
// If dir is empty, uses current working directory.
func DetectWorktreeIn(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		return "main"
	}

	gitRoot := strings.TrimSpace(string(out))

	cwd := dir
	if cwd == "" {
		var err2 error
		cwd, err2 = os.Getwd()
		if err2 != nil {
			return "main"
		}
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "main"
	}

	return detectFromPaths(gitRoot, absDir)
}

func detectFromPaths(gitRoot, cwd string) string {
	if cwd == gitRoot {
		return "main"
	}
	// In a worktree — extract the last path component
	return filepath.Base(cwd)
}
