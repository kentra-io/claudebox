package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/config"
	"github.com/swarmhq/claudebox/internal/docker"
	"github.com/swarmhq/claudebox/internal/naming"
)

const networkName = "claudebox-net"

// RunCommand orchestrates container creation and starts a Claude session.
func RunCommand(cmd docker.Commander, cfg config.Config) int {
	projectPath, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine working directory: %v\n", err)
		return 1
	}

	worktree := naming.DetectWorktree()
	name := naming.ContainerName(projectPath, worktree)
	prefix := naming.ComposePrefix(projectPath, worktree)

	// 1. Ensure infrastructure
	if err := docker.EnsureImage(cmd, cfg.Image); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	if err := docker.EnsureNetwork(cmd, networkName); err != nil {
		fmt.Fprintf(os.Stderr, "failed to ensure network: %v\n", err)
		return 1
	}
	if err := docker.EnsureSocketProxy(cmd, networkName); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start socket proxy: %v\n", err)
		return 1
	}

	// 2. Create/reuse container
	if !docker.IsRunning(cmd, name) {
		err := docker.CreateContainer(cmd, docker.ContainerOpts{
			Name:          name,
			ImageName:     cfg.Image,
			ProjectPath:   projectPath,
			Worktree:      worktree,
			ComposePrefix: prefix,
			NetworkName:   networkName,
			Config:        cfg,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to create container: %v\n", err)
			return 1
		}

		if err := docker.CopyClaudeDir(cmd, name); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		}
		if err := docker.ProvisionKeychainCredentials(cmd, name); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
	}

	// 3. Start claude session
	claudeArgs := []string{"exec", "-it", name, "claude", "--dangerously-skip-permissions"}
	if cfg.Claude.Model != "" {
		claudeArgs = append(claudeArgs, "--model", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns > 0 {
		claudeArgs = append(claudeArgs, "--max-turns", fmt.Sprintf("%d", cfg.Claude.MaxTurns))
	}
	if cfg.Claude.SystemPrompt != "" {
		claudeArgs = append(claudeArgs, "--system-prompt", cfg.Claude.SystemPrompt)
	}

	return cmd.RunInteractive("docker", claudeArgs...)
}
