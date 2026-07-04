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
// Identical to ContainerName — both use the same deterministic hash.
func ComposePrefix(projectPath string, worktree string) string {
	return ContainerName(projectPath, worktree)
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

	// filepath.Abs("") returns os.Getwd(), so this handles both the empty
	// and non-empty dir cases correctly.
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "main"
	}

	return detectFromPaths(gitRoot, absDir)
}

// ProjectImageName returns the deterministic Docker image name for a project.
// Format: claudebox-project-<sha256(projectPath)[:12]>:latest
// All worktrees of a project share the same image.
func ProjectImageName(projectPath string) string {
	h := sha256.Sum256([]byte(projectPath))
	return "claudebox-project-" + fmt.Sprintf("%x", h)[:12] + ":latest"
}

// CanonicalProjectRoot resolves a project path to the git repository root.
// In a worktree, .claudebox/ is checked out locally, so FindClaudeboxDir
// returns the worktree path instead of the git root. This function ensures
// all worktrees resolve to the same canonical root for image naming.
// Falls back to the input path if not in a git repo.
func CanonicalProjectRoot(projectRoot string) string {
	gitCommon := GitCommonDirIn(projectRoot)
	if gitCommon == "" {
		return projectRoot
	}
	return filepath.Dir(gitCommon)
}

func detectFromPaths(gitRoot, cwd string) string {
	if cwd == gitRoot {
		return "main"
	}
	// In a worktree — extract the last path component
	return filepath.Base(cwd)
}

// WorktreeRoot returns the absolute path to the current worktree's top-level
// directory (as opposed to the shared .git directory, which for submodules
// and external worktrees lives outside the worktree). Returns "" on error.
func WorktreeRoot() string {
	return WorktreeRootIn("")
}

// WorktreeRootIn returns the absolute path to the worktree's top-level
// directory for the given directory. If dir is empty, uses the current
// working directory. Returns "" on error.
func WorktreeRootIn(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// resolveGitDir resolves a potentially relative git dir path against a base directory.
func resolveGitDir(rawGitDir, baseDir string) string {
	if filepath.IsAbs(rawGitDir) {
		return filepath.Clean(rawGitDir)
	}
	return filepath.Clean(filepath.Join(baseDir, rawGitDir))
}

// GitCommonDir returns the absolute path to the shared .git directory.
// Returns "" if not in a git repository.
func GitCommonDir() string {
	return GitCommonDirIn("")
}

// GitCommonDirIn returns the absolute path to the shared .git directory
// for the given directory. If dir is empty, uses current working directory.
// Returns "" on error.
func GitCommonDirIn(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--git-common-dir")
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}

	raw := strings.TrimSpace(string(out))

	baseDir := dir
	if baseDir == "" {
		baseDir, err = os.Getwd()
		if err != nil {
			return ""
		}
	}

	return resolveGitDir(raw, baseDir)
}
