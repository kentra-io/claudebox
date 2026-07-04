package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
provisioning:
  bind_claude_dir: true
  elements: []
docker:
  testcontainers: false
`

const dockerfileTemplate = `FROM claudebox-agent:latest

# Add project-specific dependencies here, e.g.:
# RUN apt-get update && apt-get install -y postgresql-client
`

// InitCommand initializes a project for claudebox use.
// Creates .claudebox/config.yaml and .claudebox/Dockerfile.
func InitCommand() int {
	return initCommand(execGitRoot)
}

// initCommand is the testable core — accepts a function for git root lookup.
func initCommand(getGitRoot func() (string, error)) int {
	root, err := getGitRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: not a git repository (or any parent up to mount point)\n")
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

	// 2. Create .claudebox/Dockerfile if absent
	dockerfilePath := filepath.Join(cbDir, "Dockerfile")
	if _, err := os.Stat(dockerfilePath); err == nil {
		fmt.Printf("skip: %s already exists\n", dockerfilePath)
	} else {
		if err := os.WriteFile(dockerfilePath, []byte(dockerfileTemplate), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", dockerfilePath, err)
			return 1
		}
		fmt.Printf("created: %s\n", dockerfilePath)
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
