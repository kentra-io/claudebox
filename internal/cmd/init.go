package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const configTemplate = `image: claudebox-agent:latest
resources:
  cpus: 2
  memory: 8g
  tmpfs_size: 2g
network:
  expose_host_ports: []
env: {}
claude:
  model: opus
  max_turns: 50
  system_prompt: ""
  idle_notification: true
  session_capture: true
provisioning:
  legacy_claude_dir: true
  elements: []
docker:
  testcontainers: false
`

// InitCommand initializes a project for claudebox use.
// Creates .claudebox/config.yaml and symlinks the claudebox skill into .claude/skills/.
func InitCommand() int {
	return initCommand(execGitRoot, userHomeDir)
}

// initCommand is the testable core — accepts functions for git root and home dir resolution.
func initCommand(getGitRoot func() (string, error), getHome func() (string, error)) int {
	root, err := getGitRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: not a git repository (or any parent up to mount point)\n")
		return 1
	}

	home, err := getHome()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not determine home directory: %v\n", err)
		return 1
	}

	// 1. Create .claudebox/config.yaml at git root
	cbDir := filepath.Join(root, ".claudebox")
	if err := os.MkdirAll(cbDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not create %s: %v\n", cbDir, err)
		return 1
	}
	configPath := filepath.Join(cbDir, "config.yaml")
	if _, err := os.Stat(configPath); err == nil {
		fmt.Printf("skip: %s already exists\n", configPath)
	} else {
		if err := os.WriteFile(configPath, []byte(configTemplate), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", configPath, err)
			return 1
		}
		fmt.Printf("created: %s\n", configPath)
	}

	// 2. Ensure .claude/skills/ directory exists
	skillsDir := filepath.Join(root, ".claude", "skills")
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not create %s: %v\n", skillsDir, err)
		return 1
	}

	// 3. Symlink .claude/skills/claudebox → ~/.claude/skills/claudebox
	symlinkPath := filepath.Join(skillsDir, "claudebox")
	target := filepath.Join(home, ".claude", "skills", "claudebox")

	existing, err := os.Readlink(symlinkPath)
	if err == nil {
		// Symlink exists
		if existing == target {
			fmt.Printf("skip: %s already points to %s\n", symlinkPath, target)
		} else {
			fmt.Fprintf(os.Stderr, "warn: %s points to %s (expected %s)\n", symlinkPath, existing, target)
		}
	} else if os.IsNotExist(err) {
		// Check if something else exists at that path (e.g., a regular file or dir)
		if info, statErr := os.Lstat(symlinkPath); statErr == nil {
			fmt.Fprintf(os.Stderr, "warn: %s exists as %s, not a symlink\n", symlinkPath, info.Mode().Type())
		} else {
			if err := os.Symlink(target, symlinkPath); err != nil {
				fmt.Fprintf(os.Stderr, "Error: could not create symlink %s: %v\n", symlinkPath, err)
				return 1
			}
			fmt.Printf("created: %s -> %s\n", symlinkPath, target)
		}
	} else {
		// Readlink failed for another reason — possibly path doesn't exist
		if err := os.Symlink(target, symlinkPath); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not create symlink %s: %v\n", symlinkPath, err)
			return 1
		}
		fmt.Printf("created: %s -> %s\n", symlinkPath, target)
	}

	// 4. Create .claude/.gitignore with sessions/ entry
	gitignorePath := filepath.Join(root, ".claude", ".gitignore")
	if _, err := os.Stat(gitignorePath); err == nil {
		// .gitignore exists — ensure sessions/ is included
		data, readErr := os.ReadFile(gitignorePath)
		if readErr == nil {
			content := string(data)
			hasEntry := false
			for _, line := range strings.Split(content, "\n") {
				if strings.TrimSpace(line) == "sessions/" {
					hasEntry = true
					break
				}
			}
			if hasEntry {
				fmt.Printf("skip: %s already contains sessions/\n", gitignorePath)
			} else {
				// Append sessions/ entry
				if len(content) > 0 && content[len(content)-1] != '\n' {
					content += "\n"
				}
				content += "sessions/\n"
				if err := os.WriteFile(gitignorePath, []byte(content), 0644); err != nil {
					fmt.Fprintf(os.Stderr, "Error: could not update %s: %v\n", gitignorePath, err)
					return 1
				}
				fmt.Printf("updated: %s (added sessions/)\n", gitignorePath)
			}
		}
	} else {
		if err := os.WriteFile(gitignorePath, []byte("sessions/\n"), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", gitignorePath, err)
			return 1
		}
		fmt.Printf("created: %s\n", gitignorePath)
	}

	return 0
}

// execGitRoot returns the git repository root for the current directory.
func execGitRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	// Trim trailing newline
	root := string(out)
	if len(root) > 0 && root[len(root)-1] == '\n' {
		root = root[:len(root)-1]
	}
	return root, nil
}

// userHomeDir wraps os.UserHomeDir for test injection.
func userHomeDir() (string, error) {
	return os.UserHomeDir()
}
