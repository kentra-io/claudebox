package docker

import (
	"fmt"
	"path/filepath"
)

// HomeSymlinkProvisioner creates symlinks inside the container from
// /home/agent/.claude (and optionally /home/agent/.agents) to the host-path
// bind mounts (e.g., /Users/alice/.claude). This lets container-relative paths
// resolve while the actual mounts live at the host path so that absolute paths
// in settings.json work without modification. The agent user owns /home/agent,
// so no root privileges are required.
type HomeSymlinkProvisioner struct {
	Cmd       Commander
	HostHome  string
	HasAgents bool
}

func (p *HomeSymlinkProvisioner) Provision(containerName string) error {
	if p.HostHome == "" || p.HostHome == "/home/agent" {
		return nil
	}
	// Ensure parent directory of host home exists inside the container so
	// the bind mount target resolves (Docker creates it, but the symlink
	// source /home/agent/.claude may not exist yet).
	parentDir := filepath.Dir(p.HostHome)
	// A pre-existing real directory at the link path makes `ln -sfn` nest the
	// link inside it (/home/agent/.claude/.claude) and exit 0, so remove the
	// path first. This never touches the bind-mounted data, which lives at
	// the host path (e.g. /Users/alice/.claude); removing a symlink argument
	// (no trailing slash) unlinks the symlink itself without recursing.
	script := fmt.Sprintf(`mkdir -p %q && rm -rf /home/agent/.claude && ln -sfn %q /home/agent/.claude`, parentDir, filepath.Join(p.HostHome, ".claude"))
	if p.HasAgents {
		script += fmt.Sprintf(` && rm -rf /home/agent/.agents && ln -sfn %q /home/agent/.agents`, filepath.Join(p.HostHome, ".agents"))
	}
	if err := runDocker(p.Cmd, "exec", containerName, "sh", "-c", script); err != nil {
		return fmt.Errorf("create home symlink: %w", err)
	}
	return nil
}
