package docker

import (
	"fmt"
	"path/filepath"
	"strings"

	"kentra.io/claudebox/internal/config"
)

// ContainerOpts holds all parameters for creating a container.
type ContainerOpts struct {
	Name           string
	ImageName      string
	ProjectPath    string
	GitDir         string
	WorktreeRoot   string
	Worktree       string
	ComposePrefix  string
	NetworkName    string
	HostHome       string // host user home (e.g. /Users/jony); used for mount targets
	ClaudeDirMount string // host path to ~/.claude; if non-empty, bind-mounted at <HostHome>/.claude
	AgentsDirMount string // host path to ~/.agents; if non-empty, bind-mounted at <HostHome>/.agents

	// SkillsOverlayMount / PluginsOverlayMount: host paths to a per-agent
	// provisioning overlay; if non-empty, bind-mounted over the box's
	// ~/.claude/skills and ~/.claude/plugins respectively, REPLACING whatever
	// the host operator has there (orchestration.md §8, agent-definition.md
	// §5.1/§11.3). Empty-by-default: no overlay mount is added, so a plain
	// box's ~/.claude is unchanged.
	SkillsOverlayMount  string
	PluginsOverlayMount string

	// ReadOnlyPaths: absolute host paths (already resolved against
	// ProjectPath by the caller) bind-mounted read-only over the RW worktree
	// mount — the anti-tamper `:ro` rider (orchestration.md §5.3/§8). Rides
	// the same overlay seam as the skills/plugins overlay above. Nil/empty:
	// no read-only mounts are added.
	ReadOnlyPaths []string

	Config config.Config
}

// CreateContainer creates and starts a new claudebox container.
func CreateContainer(cmd Commander, opts ContainerOpts) error {
	args := []string{
		"create",
		"--name", opts.Name,
		"--network", opts.NetworkName,
		"--label", "claudebox.managed=true",
		"--label", "claudebox.project-path=" + opts.ProjectPath,
		"--label", "claudebox.compose-prefix=" + opts.ComposePrefix,
		"--label", "claudebox.worktree=" + opts.Worktree,
		"--entrypoint", "tail",
		"--cap-drop=ALL",
		"--cap-add=NET_RAW",
		"--security-opt=no-new-privileges",
		"--tmpfs", fmt.Sprintf("/tmp:size=%s,exec", opts.Config.Resources.TmpfsSize),
		"--cpus", fmt.Sprintf("%d", opts.Config.Resources.CPUs),
		"--memory", opts.Config.Resources.Memory,
	}

	// Mount strategy: always mount the real worktree top-level directory so
	// the container sees the actual working tree contents. For submodules
	// and external `git worktree add` targets, the git dir lives outside the
	// worktree (e.g. super/.git/modules/<name>), so it is mounted separately
	// when it isn't already covered by the worktree mount.
	mountRoot := opts.WorktreeRoot
	if mountRoot == "" {
		mountRoot = opts.ProjectPath
	}
	args = append(args, "-v", fmt.Sprintf("%s:%s", mountRoot, mountRoot))

	if opts.GitDir != "" && !isSubpath(mountRoot, opts.GitDir) {
		args = append(args, "-v", fmt.Sprintf("%s:%s", opts.GitDir, opts.GitDir))
	}

	// Bind-mount host's ~/.claude and ~/.agents at their host paths so that
	// absolute paths in settings.json resolve naturally. A symlink provisioner
	// creates /home/agent/.claude → <hostHome>/.claude (no root needed).
	if opts.ClaudeDirMount != "" && opts.HostHome != "" {
		args = append(args, "-v", fmt.Sprintf("%s:%s/.claude", opts.ClaudeDirMount, opts.HostHome))
	}
	if opts.AgentsDirMount != "" && opts.HostHome != "" {
		args = append(args, "-v", fmt.Sprintf("%s:%s/.agents", opts.AgentsDirMount, opts.HostHome))
	}

	// Per-agent skill/plugin provisioning overlay (orchestration.md §8,
	// agent-definition.md §5.1/§11.3): mounted at the SAME host-facing path
	// ~/.claude resolves through (<HostHome>/.claude when HostHome is set —
	// the same path ClaudeDirMount above lands at and /home/agent/.claude is
	// later symlinked to — otherwise the container's own /home/agent/.claude
	// directly). This shadows exactly the skills/plugins subdirectories,
	// replacing the host operator's scope there, while leaving auth,
	// CLAUDE.md, MCP config, and the project's own worktree
	// (<project>/.claude/skills) untouched. Empty-by-default: when neither
	// field is set, no overlay mount is added and the box is unchanged.
	claudeHome := "/home/agent/.claude"
	if opts.HostHome != "" {
		claudeHome = filepath.Join(opts.HostHome, ".claude")
	}
	if opts.SkillsOverlayMount != "" {
		args = append(args, "-v", fmt.Sprintf("%s:%s/skills", opts.SkillsOverlayMount, claudeHome))
	}
	if opts.PluginsOverlayMount != "" {
		args = append(args, "-v", fmt.Sprintf("%s:%s/plugins", opts.PluginsOverlayMount, claudeHome))
	}

	// Read-only rider (orchestration.md §5.3/§8): nest a `:ro` bind mount over
	// each declared path so a write from inside the box fails, without
	// affecting the rest of the RW worktree mount above. Paths mirror 1:1
	// between host and container (mountRoot is mounted at its own host path),
	// so the same absolute path is used on both sides.
	for _, p := range opts.ReadOnlyPaths {
		args = append(args, "-v", fmt.Sprintf("%s:%s:ro", p, p))
	}

	args = append(args,
		"-w", opts.ProjectPath,
		"-e", "DOCKER_HOST=tcp://claudebox-socket-proxy:2375",
		"-e", "COMPOSE_PROJECT_NAME="+opts.ComposePrefix,
		"-e", "CLAUDEBOX_CONTAINER_NAME="+opts.Name,
		"-e", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	)

	// Testcontainers support: label + env vars + host entry
	if opts.Config.Docker.TestcontainersEnabled() {
		args = append(args,
			"--label", "claudebox.allow-port-publish=true",
			"-e", "TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal",
			"-e", "TESTCONTAINERS_RYUK_DISABLED=true",
			"--add-host=host.docker.internal:host-gateway",
		)
	}

	// Add custom env vars
	for k, v := range opts.Config.Env {
		args = append(args, "-e", k+"="+v)
	}

	// Image and entrypoint arg
	args = append(args, opts.ImageName, "-f", "/dev/null")

	if err := runDocker(cmd, args...); err != nil {
		return err
	}
	return runDocker(cmd, "start", opts.Name)
}

// isSubpath reports whether child is inside (or equal to) parent.
func isSubpath(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// DestroyContainer force-removes a container.
func DestroyContainer(cmd Commander, name string) error {
	return runDocker(cmd, "rm", "-f", name)
}

// ContainerInfo holds parsed container information.
type ContainerInfo struct {
	Name        string
	Status      string
	ProjectPath string
	Worktree    string
}

// ListContainers returns all claudebox-managed containers.
func ListContainers(cmd Commander) ([]ContainerInfo, error) {
	stdout, _, exitCode, err := cmd.Run("docker", "ps", "-a",
		"--filter", "label=claudebox.managed=true",
		"--format", `{{.Names}}\t{{.Status}}\t{{.Label "claudebox.project-path"}}\t{{.Label "claudebox.worktree"}}`)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("docker ps exited %d", exitCode)
	}

	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return nil, nil
	}

	var containers []ContainerInfo
	for _, line := range strings.Split(stdout, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 4 {
			continue
		}
		containers = append(containers, ContainerInfo{
			Name:        parts[0],
			Status:      parts[1],
			ProjectPath: parts[2],
			Worktree:    parts[3],
		})
	}
	return containers, nil
}

// IsRunning checks if a container exists and is running.
func IsRunning(cmd Commander, name string) bool {
	stdout, _, exitCode, _ := cmd.Run("docker", "inspect", "-f", "{{.State.Running}}", name)
	return exitCode == 0 && strings.TrimSpace(stdout) == "true"
}

// ContainerExists checks if a container exists (running or stopped).
func ContainerExists(cmd Commander, name string) bool {
	_, _, exitCode, _ := cmd.Run("docker", "inspect", "-f", "{{.Id}}", name)
	return exitCode == 0
}

// StartContainer starts an existing stopped container.
func StartContainer(cmd Commander, name string) error {
	return runDocker(cmd, "start", name)
}

// HasActiveSessions returns running claudebox containers that have an active
// Claude Code process (claude/node). It lists running managed containers, then
// checks each for a claude process via "docker top".
func HasActiveSessions(cmd Commander) ([]ContainerInfo, error) {
	stdout, _, exitCode, err := cmd.Run("docker", "ps",
		"--filter", "label=claudebox.managed=true",
		"--format", `{{.Names}}\t{{.Status}}\t{{.Label "claudebox.project-path"}}\t{{.Label "claudebox.worktree"}}`)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("docker ps exited %d", exitCode)
	}

	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return nil, nil
	}

	var active []ContainerInfo
	for _, line := range strings.Split(stdout, "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 4 {
			continue
		}
		name := parts[0]
		if hasClaudeProcess(cmd, name) {
			active = append(active, ContainerInfo{
				Name:        name,
				Status:      parts[1],
				ProjectPath: parts[2],
				Worktree:    parts[3],
			})
		}
	}
	return active, nil
}

// hasClaudeProcess checks if a container has a running claude process.
func hasClaudeProcess(cmd Commander, containerName string) bool {
	stdout, _, exitCode, _ := cmd.Run("docker", "top", containerName)
	if exitCode != 0 {
		return false
	}
	for _, line := range strings.Split(stdout, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "claude") {
			return true
		}
	}
	return false
}
