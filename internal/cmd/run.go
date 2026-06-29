package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

const networkName = "claudebox-net"

// RunCommand orchestrates container creation and starts a Claude session.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func RunCommand(cmd docker.Commander, cfg config.Config, getenv ...func(string) string) int {
	// Auto-select project image if .claudebox/Dockerfile exists and image wasn't overridden.
	if cfg.Image == config.Defaults().Image {
		if projectRoot, found := config.FindClaudeboxDir(""); found {
			if _, err := os.Stat(filepath.Join(projectRoot, ".claudebox", "Dockerfile")); err == nil {
				cfg.Image = naming.ProjectImageName(naming.CanonicalProjectRoot(projectRoot))
			}
		}
	}

	projectPath, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine working directory: %v\n", err)
		return 1
	}

	worktree := naming.DetectWorktree()
	gitDir := naming.GitCommonDir()
	gitRoot := gitRootFromDir(gitDir)
	name := naming.ContainerName(projectPath, worktree)
	prefix := naming.ComposePrefix(projectPath, worktree)

	// 1. Ensure infrastructure.
	// EnsureImage, EnsureNetwork, and the agent IsRunning check are all
	// independent — run them in parallel to save ~2 serial docker round-trips.
	type ensureResult struct{ err error }
	imgCh := make(chan ensureResult, 1)
	netCh := make(chan ensureResult, 1)

	go func() { imgCh <- ensureResult{docker.EnsureImage(cmd, cfg.Image)} }()
	go func() { netCh <- ensureResult{docker.EnsureNetwork(cmd, networkName)} }()

	agentRunning := docker.IsRunning(cmd, name)

	if r := <-imgCh; r.err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", r.err)
		return 1
	}
	if r := <-netCh; r.err != nil {
		fmt.Fprintf(os.Stderr, "failed to ensure network: %v\n", r.err)
		return 1
	}

	// EnsureSocketProxy may need to create the proxy container on the network,
	// so it runs after EnsureNetwork completes.
	if err := docker.EnsureSocketProxy(cmd, networkName); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start socket proxy: %v\n", err)
		return 1
	}

	// 2. Validate auth before provisioning credentials into the container.
	if !agentRunning {
		if !docker.CheckAuthStatus(cmd) {
			fmt.Println("Credentials expired or missing. Launching claude auth login...")
			fmt.Println("Note: code entry is not supported here. If the browser doesn't open, run 'claude auth login' directly in your terminal.")
			exitCode := cmd.RunInteractive("claude", "auth", "login")
			if exitCode != 0 {
				fmt.Fprintf(os.Stderr, "claude auth login failed\n")
				return 1
			}
			if !docker.CheckAuthStatus(cmd) {
				fmt.Fprintf(os.Stderr, "Authentication still invalid after login. Run 'claude auth login' directly in your terminal, then re-run 'cb run'.\n")
				return 1
			}
		}

		// Resolve ~/.claude and ~/.agents for bind mount when configured.
		var hostHome, claudeDirMount, agentsDirMount string
		if cfg.Provisioning.IsBindMount() {
			if home, err := os.UserHomeDir(); err == nil {
				hostHome = home
				claudeDir := filepath.Join(home, ".claude")
				if info, err := os.Stat(claudeDir); err == nil && info.IsDir() {
					claudeDirMount = claudeDir
				}
				agentsDir := filepath.Join(home, ".agents")
				if info, err := os.Stat(agentsDir); err == nil && info.IsDir() {
					agentsDirMount = agentsDir
				}
			}
		}

		err := docker.CreateContainer(cmd, docker.ContainerOpts{
			Name:           name,
			ImageName:      cfg.Image,
			ProjectPath:    projectPath,
			GitDir:         gitDir,
			GitRoot:        gitRoot,
			Worktree:       worktree,
			ComposePrefix:  prefix,
			NetworkName:    networkName,
			HostHome:       hostHome,
			ClaudeDirMount: claudeDirMount,
			AgentsDirMount: agentsDirMount,
			Config:         cfg,
		})
		if err != nil {
			// Container may already exist but be stopped (e.g. after OS restart).
			// Try to restart it; if that also fails, report the original create error.
			if startErr := docker.StartContainer(cmd, name); startErr != nil {
				fmt.Fprintf(os.Stderr, "failed to create container: %v\n", err)
				return 1
			}
		}

		bundle := buildContextBundle(cmd, cfg, projectPath)
		if err := bundle.Provision(name); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		// In bind-mount mode, host settings.json is authoritative — skip hook
		// injection but still set up learning directories. In legacy/element
		// modes, inject all hooks into the container's settings.json.
		if cfg.Provisioning.IsBindMount() {
			if gitRoot != "" && cfg.Claude.ContinuousLearningEnabled() {
				if err := docker.SetupContinuousLearningDirs(cmd, name, projectPath); err != nil {
					fmt.Fprintf(os.Stderr, "warning: continuous learning dirs: %v\n", err)
				}
			}
		} else {
			if cfg.Claude.IdleNotification == nil || *cfg.Claude.IdleNotification {
				if err := docker.InjectIdleNotificationHook(cmd, name); err != nil {
					fmt.Fprintf(os.Stderr, "warning: idle notification hook: %v\n", err)
				}
			}
			if gitRoot != "" && cfg.Claude.SessionCaptureEnabled() {
				sessionsDir := filepath.Join(gitRoot, ".claude", "sessions")
				if err := os.MkdirAll(sessionsDir, 0755); err != nil {
					fmt.Fprintf(os.Stderr, "warning: create sessions dir: %v\n", err)
				}
				if err := docker.InjectSessionCaptureHook(cmd, name); err != nil {
					fmt.Fprintf(os.Stderr, "warning: session capture hook: %v\n", err)
				}
			}
			if gitRoot != "" && cfg.Claude.ContinuousLearningEnabled() {
				if err := docker.InjectContinuousLearningHooks(cmd, name, projectPath); err != nil {
					fmt.Fprintf(os.Stderr, "warning: continuous learning hooks: %v\n", err)
				}
			}
		}
	}

	// 3. Start claude session
	claudeArgs := []string{"claude", "--dangerously-skip-permissions"}
	if cfg.Claude.Model != "" {
		claudeArgs = append(claudeArgs, "--model", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns > 0 {
		claudeArgs = append(claudeArgs, "--max-turns", fmt.Sprintf("%d", cfg.Claude.MaxTurns))
	}
	if cfg.Claude.SystemPrompt != "" {
		claudeArgs = append(claudeArgs, "--system-prompt", cfg.Claude.SystemPrompt)
	}

	return dockerExecInteractive(cmd, name, getenv, claudeArgs...)
}

// gitRootFromDir derives the git repository root from the .git common dir path.
// Returns "" if gitDir is empty.
func gitRootFromDir(gitDir string) string {
	if gitDir == "" {
		return ""
	}
	return filepath.Dir(gitDir)
}

// buildContextBundle assembles the provisioners for a new container based on config.
//
// Bind-mount mode: ~/.claude is bind-mounted, so no copy is needed. Credentials
// are still provisioned (writes .credentials.json via the mount, persisting on host).
//
// Legacy mode: CopyClaudeDir runs first (optional) so that ~/.claude is available
// before ProvisionKeychainCredentials overwrites .credentials.json with fresh data.
//
// Non-legacy mode: credentials come first since there is no wholesale copy.
func buildContextBundle(cmd docker.Commander, cfg config.Config, projectPath string) *docker.ContextBundle {
	b := new(docker.ContextBundle)

	if cfg.Provisioning.IsBindMount() {
		home, _ := os.UserHomeDir()
		hasAgents := false
		if home != "" {
			if info, err := os.Stat(filepath.Join(home, ".agents")); err == nil && info.IsDir() {
				hasAgents = true
			}
		}
		b.AddOptional(&docker.HomeSymlinkProvisioner{Cmd: cmd, HostHome: home, HasAgents: hasAgents})
		b.Add(&docker.CredentialsProvisioner{Cmd: cmd})
	} else if cfg.Provisioning.IsLegacy() {
		b.AddOptional(&docker.ClaudeDirProvisioner{Cmd: cmd})
		b.Add(&docker.CredentialsProvisioner{Cmd: cmd})
	} else {
		b.Add(&docker.CredentialsProvisioner{Cmd: cmd})
		for _, elem := range cfg.Provisioning.Elements {
			switch elem {
			case "mcp_servers":
				b.AddOptional(&docker.MCPProvisioner{Cmd: cmd, ProjectPath: projectPath})
			}
		}
	}

	b.AddOptional(&docker.GitIdentityProvisioner{Cmd: cmd})

	return b
}
