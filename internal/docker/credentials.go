package docker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// sedEscape escapes a string for use as a literal in a sed s||| pattern.
// Escapes the pipe delimiter, backslashes, and BRE metacharacters.
func sedEscape(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`|`, `\|`,
		`.`, `\.`,
		`*`, `\*`,
		`[`, `\[`,
		`^`, `\^`,
		`$`, `\$`,
	)
	return r.Replace(s)
}

// CopyClaudeDir copies ~/.claude into the container via tar.
func CopyClaudeDir(cmd Commander, containerName string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("cannot determine home directory: %w", err)
	}

	claudeDir := filepath.Join(home, ".claude")
	if _, err := os.Stat(claudeDir); os.IsNotExist(err) {
		return nil // nothing to copy
	}

	// Copy .claude into the container, resolving symlinks so that e.g. skill
	// symlinks (which often point outside .claude via relative paths like
	// ../../.agents/skills/foo) become real files inside the container.
	// We use cp -RLp to a temp dir first because macOS bsdtar -h does not
	// reliably dereference relative symlinks that escape the archive root.
	//
	// Home and container name are passed as positional args ($1, $2) to avoid
	// shell injection from paths containing metacharacters.
	_, stderr, exitCode, err := cmd.Run("sh", "-c",
		`tmp=$(mktemp -d) && cp -RLp "$1/.claude" "$tmp/.claude" 2>/dev/null; docker exec "$2" mkdir -p /home/agent/.claude && tar cf - -C "$tmp" .claude | docker exec -i "$2" tar --no-same-owner -xf - -C /home/agent/; rc=$?; rm -rf "$tmp"; exit $rc`,
		"--", home, containerName)
	if err != nil {
		return fmt.Errorf("copy .claude failed: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("copy .claude exited %d: %s", exitCode, stderr)
	}

	// Rewrite hardcoded host home paths in settings.json so hooks resolve
	// inside the container. The home path is escaped for sed to prevent
	// regex metacharacters from being interpreted.
	settingsPath := "/home/agent/.claude/settings.json"
	escaped := sedEscape(home)
	_, _, exitCode, err = cmd.Run("docker", "exec", containerName,
		"sed", "-i", fmt.Sprintf(`s|%s|/home/agent|g`, escaped), settingsPath)
	if err != nil || exitCode != 0 {
		// Non-fatal: settings.json may not exist
		return nil
	}

	return nil
}

// ClaudeDirProvisioner wraps CopyClaudeDir for use in a ContextBundle.
type ClaudeDirProvisioner struct{ Cmd Commander }

func (p *ClaudeDirProvisioner) Provision(name string) error {
	return CopyClaudeDir(p.Cmd, name)
}

// CopyClaudeDirFrom copies a caller-materialized `.claude` directory (sourceDir)
// into the container as /home/agent/.claude — the per-agent provisioning mode
// (config.Provisioning.ClaudeDirSource). Unlike CopyClaudeDir it does NOT read
// the host ~/.claude and does NOT rewrite host-home paths in settings.json: the
// source is caller-authored for the container, so its paths are already
// container-correct. Contents are copied (not bind-mounted) so the box's writes
// (cache/session state) stay container-local and never leak back into the
// worktree source. Symlinks are dereferenced (cp -RLp) exactly like CopyClaudeDir.
func CopyClaudeDirFrom(cmd Commander, containerName, sourceDir string) error {
	info, err := os.Stat(sourceDir)
	if err != nil {
		return fmt.Errorf("claude_dir_source %q: %w", sourceDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("claude_dir_source %q is not a directory", sourceDir)
	}

	// sourceDir contents → tmp/.claude → tar into container /home/agent/ so it
	// lands as /home/agent/.claude. Source dir and container name are passed as
	// positional args ($1, $2) to avoid shell injection from path metacharacters.
	_, stderr, exitCode, err := cmd.Run("sh", "-c",
		`tmp=$(mktemp -d) && mkdir "$tmp/.claude" && cp -RLp "$1/." "$tmp/.claude/" 2>/dev/null; docker exec "$2" mkdir -p /home/agent/.claude && tar cf - -C "$tmp" .claude | docker exec -i "$2" tar --no-same-owner -xf - -C /home/agent/; rc=$?; rm -rf "$tmp"; exit $rc`,
		"--", sourceDir, containerName)
	if err != nil {
		return fmt.Errorf("copy claude_dir_source failed: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("copy claude_dir_source exited %d: %s", exitCode, stderr)
	}
	return nil
}

// ClaudeDirSourceProvisioner copies a caller-materialized .claude directory into
// the container (the config.Provisioning.ClaudeDirSource mode).
type ClaudeDirSourceProvisioner struct {
	Cmd       Commander
	SourceDir string
}

func (p *ClaudeDirSourceProvisioner) Provision(name string) error {
	return CopyClaudeDirFrom(p.Cmd, name, p.SourceDir)
}

// CredentialsProvisioner wraps ProvisionKeychainCredentials for use in a ContextBundle.
type CredentialsProvisioner struct{ Cmd Commander }

func (p *CredentialsProvisioner) Provision(name string) error {
	return ProvisionKeychainCredentials(p.Cmd, name)
}

// MCPProvisioner extracts local/user-scoped MCP servers from the host's ~/.claude.json
// and writes a reconstructed ~/.claude.json into the container. It is a noop if
// ~/.claude.json is absent or has no entry for the given project path.
type MCPProvisioner struct {
	Cmd         Commander
	ProjectPath string
}

func (p *MCPProvisioner) Provision(name string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil // noop: cannot determine home
	}

	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return nil // noop: file absent
	}

	var hostClaude map[string]interface{}
	if err := json.Unmarshal(data, &hostClaude); err != nil {
		return nil // noop: malformed JSON, nothing to extract
	}

	mcpServers, ok := hostClaude["mcpServers"].(map[string]interface{})
	if !ok {
		return nil // noop: no mcpServers section
	}

	projectEntry, ok := mcpServers[p.ProjectPath]
	if !ok {
		return nil // noop: no entry for this project
	}

	reconstructed := map[string]interface{}{
		"hasCompletedOnboarding": true,
		// Opts out of the Opus 4.7 "launch effort" pin, which otherwise overrides
		// settings.json's effortLevel with xhigh on every fresh container.
		"unpinOpus47LaunchEffort": true,
		"mcpServers": map[string]interface{}{
			p.ProjectPath: projectEntry,
		},
	}

	out, err := json.MarshalIndent(reconstructed, "", "  ")
	if err != nil {
		return fmt.Errorf("mcp: marshal ~/.claude.json: %w", err)
	}

	if err := runDockerWithInput(p.Cmd, string(out),
		"exec", "-i", name,
		"sh", "-c", "cat > /home/agent/.claude.json"); err != nil {
		return fmt.Errorf("mcp: write ~/.claude.json: %w", err)
	}

	return nil
}

// InjectIdleNotificationHook installs a Claude Code Stop hook inside the container
// that writes a terminal bell (\a) to /dev/tty when Claude finishes a task.
func InjectIdleNotificationHook(cmd Commander, containerName string) error {
	script := `s=/home/agent/.claude/settings.json
mkdir -p /home/agent/.claude
[ -f "$s" ] || echo '{}' > "$s"
jq '.hooks.Stop = (.hooks.Stop // []) + [{"matcher":"","hooks":[{"type":"command","command":"[ -e /dev/tty ] && printf \"\\a\" > /dev/tty || true"}]}]' "$s" > /tmp/.cb_s && mv /tmp/.cb_s "$s"`
	if err := runDocker(cmd, "exec", containerName, "sh", "-c", script); err != nil {
		return fmt.Errorf("inject idle notification hook: %w", err)
	}
	return nil
}

// GitIdentityProvisioner copies the host's git user.name and user.email
// into the container so commits are attributed correctly.
type GitIdentityProvisioner struct {
	Cmd Commander
}

func (p *GitIdentityProvisioner) Provision(containerName string) error {
	for _, key := range []string{"user.name", "user.email"} {
		val, _, exitCode, _ := p.Cmd.Run("git", "config", "--global", key)
		if exitCode == 0 {
			val = strings.TrimSpace(val)
			if val != "" {
				// Best-effort: git identity is optional, failure is non-fatal
				_ = runDocker(p.Cmd, "exec", containerName, "git", "config", key, val)
			}
		}
	}
	return nil
}

// CheckAuthStatus uses the Claude CLI to check if the host is authenticated.
// Returns true if logged in with a valid (non-expired) token.
func CheckAuthStatus(cmd Commander) bool {
	stdout, _, exitCode, err := cmd.Run("claude", "auth", "status", "--json")
	if err != nil || exitCode != 0 {
		return false
	}
	var status struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(stdout)), &status) != nil {
		return false
	}
	return status.LoggedIn
}

// ProvisionKeychainCredentials extracts credentials from macOS Keychain
// and writes them into the container.
func ProvisionKeychainCredentials(cmd Commander, containerName string) error {
	// Extract from macOS Keychain (requires macOS with 'security' CLI)
	stdout, _, exitCode, err := cmd.Run("security", "find-generic-password",
		"-s", "Claude Code-credentials", "-w")
	if err != nil || exitCode != 0 {
		return fmt.Errorf("failed to read credentials from Keychain (requires macOS). Make sure you are logged in: claude auth login")
	}

	if err := validateOAuthCredentials(stdout); err != nil {
		return err
	}
	return writeCredentialsToContainer(cmd, containerName, stdout)
}

// validateOAuthCredentials checks that a credentials blob is the JSON shape
// Claude Code expects (claudeAiOauth.accessToken) and that the token is not
// expired. Shared by the keychain (macOS) and file (in-box/Linux) credential
// paths so both enforce identical structure.
func validateOAuthCredentials(credentials string) error {
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(credentials), &parsed); err != nil {
		return fmt.Errorf("credentials are not valid JSON. Re-run: claude auth login")
	}
	oauth, ok := parsed["claudeAiOauth"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("credentials missing claudeAiOauth. Re-run: claude auth login")
	}
	if _, ok := oauth["accessToken"].(string); !ok {
		return fmt.Errorf("credentials missing accessToken. Re-run: claude auth login")
	}
	if expiresAt, ok := oauth["expiresAt"].(string); ok {
		if t, err := time.Parse(time.RFC3339, expiresAt); err == nil && time.Now().After(t) {
			return fmt.Errorf("access token expired at %s. Re-run: claude auth login", expiresAt)
		}
	}
	return nil
}

// writeCredentialsToContainer injects the validated credentials blob and the
// .claude.json onboarding marker INTO the container (via docker exec -i, so the
// token lands only inside the container — never on the host / worktree). Shared
// by the keychain and file credential paths.
func writeCredentialsToContainer(cmd Commander, containerName, credentials string) error {
	if err := runDockerWithInput(cmd, credentials,
		"exec", "-i", containerName,
		"sh", "-c", "mkdir -p /home/agent/.claude && cat > /home/agent/.claude/.credentials.json && chmod 600 /home/agent/.claude/.credentials.json"); err != nil {
		return fmt.Errorf("failed to provision credentials into container: %w", err)
	}

	// Write .claude.json (onboarding marker).
	// unpinOpus47LaunchEffort: true opts out of the Opus 4.7 "launch effort" pin;
	// otherwise Claude Code overrides settings.json's effortLevel with xhigh on
	// every fresh container.
	// json.MarshalIndent cannot fail on a simple map[string]bool literal
	claudeJSON, _ := json.MarshalIndent(map[string]bool{
		"hasCompletedOnboarding":  true,
		"unpinOpus47LaunchEffort": true,
	}, "", "  ")
	if err := runDockerWithInput(cmd, string(claudeJSON),
		"exec", "-i", containerName,
		"sh", "-c", "cat > /home/agent/.claude.json"); err != nil {
		return fmt.Errorf("failed to write .claude.json: %w", err)
	}

	return nil
}

// ProvisionFileCredentials reads OAuth credentials from a host .credentials.json
// FILE (not the macOS keychain) and injects them into the container. Used by the
// claude_dir_source provisioning mode — in particular in-box (Linux), where the
// keychain provisioner cannot run, cb reads the outer box's own
// ~/.claude/.credentials.json (located via self-inspect, see cmd.RunCommand) and
// injects it into the freshly-created sibling box. The token lands ONLY inside
// the container, never in the worktree claude_dir_source directory.
func ProvisionFileCredentials(cmd Commander, containerName, credPath string) error {
	data, err := os.ReadFile(credPath)
	if err != nil {
		return fmt.Errorf("read credentials file %q: %w (has the outer box authenticated? run 'claude auth login')", credPath, err)
	}
	if err := validateOAuthCredentials(string(data)); err != nil {
		return err
	}
	return writeCredentialsToContainer(cmd, containerName, string(data))
}

// FileCredentialsProvisioner wraps ProvisionFileCredentials for a ContextBundle.
type FileCredentialsProvisioner struct {
	Cmd      Commander
	CredPath string
}

func (p *FileCredentialsProvisioner) Provision(name string) error {
	return ProvisionFileCredentials(p.Cmd, name, p.CredPath)
}
