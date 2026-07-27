package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

const networkName = "claudebox-net"

// RunOpts carries optional flags for RunCommand.
type RunOpts struct {
	// Detach ensures the box exists and is provisioned, then prints its name
	// and returns 0 WITHOUT attaching an interactive Claude session. Used by
	// non-interactive callers (e.g. the orchestration launcher) that need a
	// meaningful exit code rather than the cosmetic "cannot attach stdin to a
	// TTY" failure of the interactive path under a non-terminal stdin.
	Detach bool
	// Out is where the detached container name is printed; defaults to os.Stdout.
	Out io.Writer
}

// RunCommand orchestrates container creation and starts a Claude session.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func RunCommand(cmd docker.Commander, cfg config.Config, opts RunOpts, getenv ...func(string) string) int {
	out := io.Writer(os.Stdout)
	if opts.Out != nil {
		out = opts.Out
	}

	// Auto-select project image if .claudebox/Dockerfile exists and image wasn't overridden.
	if cfg.Image == config.Defaults().Image {
		if projectRoot, found := config.FindClaudeboxDir(""); found {
			if _, err := os.Stat(filepath.Join(projectRoot, ".claudebox", "Dockerfile")); err == nil {
				cfg.Image = naming.ProjectImageName(naming.CanonicalProjectRoot(projectRoot))
			}
		}
	}

	envLookup := os.Getenv
	if len(getenv) > 0 && getenv[0] != nil {
		envLookup = getenv[0]
	}

	projectPath, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine working directory: %v\n", err)
		return 1
	}

	worktree := naming.DetectWorktree()
	gitDir := naming.GitCommonDir()
	worktreeRoot := naming.WorktreeRoot()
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
	if err := docker.EnsureSocketProxy(cmd, networkName, cfg.Security.NestedBoxCreationAllowed()); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start socket proxy: %v\n", err)
		return 1
	}

	// 2. Validate auth before provisioning credentials into the container.
	// Skipped entirely for env_auth boxes: they authenticate per-exec via a
	// caller-supplied CLAUDE_CODE_OAUTH_TOKEN (see buildContextBundle), so the
	// CALLER's host session state (what CheckAuthStatus inspects) is
	// irrelevant — and blocking here would defeat the whole point of the
	// knob, since a dead rotating host session is exactly the incident
	// condition env_auth exists to route around (harness issue #3).
	envAuthBox := cfg.Provisioning.HasClaudeDirSource() && cfg.Provisioning.IsEnvAuth()
	if !agentRunning {
		if !envAuthBox && !docker.CheckAuthStatus(cmd) {
			// Detached callers have no terminal — never launch the interactive
			// login. Fail fast with a clear, actionable message instead.
			if opts.Detach {
				fmt.Fprintln(os.Stderr, "credentials expired or missing; run 'cb login' or 'claude auth login' interactively, then retry")
				return 1
			}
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
		// In the per-agent claude_dir_source mode, NOTHING from the host is
		// bound or copied (the box's ~/.claude is copied from the materialized
		// source, and only .credentials.json is injected — see
		// buildContextBundle), so these stay empty and no host mount is added.
		var hostHome, claudeDirMount, agentsDirMount string
		if !cfg.Provisioning.HasClaudeDirSource() && cfg.Provisioning.IsBindMount() {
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

		// Resolve declared read-only paths (spec/tasks/test files) against the
		// project root; already-absolute paths are used as-is. Anti-tamper
		// guard (orchestration.md §5.3): the box cannot write to what it is
		// graded against.
		var readOnlyPaths []string
		for _, p := range cfg.Provisioning.ReadOnlyPaths {
			if filepath.IsAbs(p) {
				readOnlyPaths = append(readOnlyPaths, filepath.Clean(p))
			} else {
				readOnlyPaths = append(readOnlyPaths, filepath.Join(projectPath, p))
			}
		}

		err := docker.CreateContainer(cmd, docker.ContainerOpts{
			Name:           name,
			ImageName:      cfg.Image,
			ProjectPath:    projectPath,
			GitDir:         gitDir,
			WorktreeRoot:   worktreeRoot,
			Worktree:       worktree,
			ComposePrefix:  prefix,
			NetworkName:    networkName,
			HostHome:       hostHome,
			ClaudeDirMount: claudeDirMount,
			AgentsDirMount: agentsDirMount,
			ReadOnlyPaths:  readOnlyPaths,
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

		// Credentials source for the claude_dir_source mode: the host
		// .credentials.json file to inject (located via self-inspect in-box,
		// else the host home). Only resolved when that mode is active and
		// env_auth is NOT set — an env_auth box carries no credentials file
		// at all (the caller authenticates it via CLAUDE_CODE_OAUTH_TOKEN on
		// docker exec instead; harness issue #3).
		var credSource string
		if cfg.Provisioning.HasClaudeDirSource() && !cfg.Provisioning.IsEnvAuth() {
			credSource = resolveCredentialsSource(cmd, envLookup)
		}

		bundle := buildContextBundle(cmd, cfg, projectPath, credSource)
		if err := bundle.Provision(name); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		// In bind-mount and claude_dir_source modes, the (bound / materialized)
		// settings.json is authoritative — skip hook injection. In legacy/element
		// modes, inject hooks into the container's settings.json.
		if !cfg.Provisioning.IsBindMount() && !cfg.Provisioning.HasClaudeDirSource() {
			if cfg.Claude.IdleNotification == nil || *cfg.Claude.IdleNotification {
				if err := docker.InjectIdleNotificationHook(cmd, name); err != nil {
					fmt.Fprintf(os.Stderr, "warning: idle notification hook: %v\n", err)
				}
			}
		}
	}

	// Detached: the box is up and provisioned. Print its name and return 0
	// without attaching an interactive session.
	if opts.Detach {
		fmt.Fprintln(out, name)
		return 0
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

// buildContextBundle assembles the provisioners for a new container based on config.
//
// claude_dir_source mode: the caller-materialized .claude is COPIED into the
// container (container-local, writable) and ONLY .credentials.json is injected
// from credSource — no host ~/.claude scope. Takes precedence over the modes
// below (it fully owns the box's ~/.claude). When env_auth is also set, the
// credentials file is skipped entirely (box authenticates via
// CLAUDE_CODE_OAUTH_TOKEN on docker exec instead).
//
// Bind-mount mode: ~/.claude is bind-mounted, so no copy is needed. Credentials
// are still provisioned (writes .credentials.json via the mount, persisting on host).
//
// Legacy mode: CopyClaudeDir runs first (optional) so that ~/.claude is available
// before ProvisionKeychainCredentials overwrites .credentials.json with fresh data.
//
// Non-legacy mode: credentials come first since there is no wholesale copy.
func buildContextBundle(cmd docker.Commander, cfg config.Config, projectPath, credSource string) *docker.ContextBundle {
	b := new(docker.ContextBundle)

	if cfg.Provisioning.HasClaudeDirSource() {
		// Copy the materialized .claude, then inject credentials from a FILE
		// (the keychain provisioner can't run in-box on Linux). Credentials
		// land only inside the container, never in the worktree source dir.
		// env_auth mode skips the credentials file entirely — the box
		// authenticates via a CLAUDE_CODE_OAUTH_TOKEN env var supplied per
		// `docker exec` by the caller (harness issue #3: a copied session
		// file forks a rotating refresh token and dies in the refresh race).
		b.Add(&docker.ClaudeDirSourceProvisioner{Cmd: cmd, SourceDir: cfg.Provisioning.ClaudeDirSource})
		if !cfg.Provisioning.IsEnvAuth() {
			b.Add(&docker.FileCredentialsProvisioner{Cmd: cmd, CredPath: credSource})
		}
	} else if cfg.Provisioning.IsBindMount() {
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

// resolveCredentialsSource locates the host .credentials.json to inject in the
// claude_dir_source mode. When cb runs INSIDE a claudebox box (detected via
// CLAUDEBOX_CONTAINER_NAME), the macOS keychain isn't available (Linux), so it
// self-inspects the box's OWN mounts to find the real host Source of its
// ~/.claude bind and reads <source>/.credentials.json from there — the same
// self-inspection pattern the proxy's lookupRequesterInfo uses, but ONLY to
// locate credentials, never to bind the dir. On the host it falls back to
// ~/.claude/.credentials.json. Returns "" if it cannot locate a source (the
// file provisioner then errors clearly).
func resolveCredentialsSource(cmd docker.Commander, lookup func(string) string) string {
	if boxName := lookup("CLAUDEBOX_CONTAINER_NAME"); boxName != "" {
		mounts, err := docker.InspectMounts(cmd, boxName)
		if err != nil {
			return ""
		}
		for _, m := range mounts {
			if strings.EqualFold(m.Type, "bind") && filepath.Base(m.Destination) == ".claude" {
				return filepath.Join(m.Source, ".credentials.json")
			}
		}
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".claude", ".credentials.json")
	}
	return ""
}
