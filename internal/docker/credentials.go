package docker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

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

	// tar cf - -C "$HOME" .claude | docker exec -i <name> tar xf - -C /home/agent/
	_, stderr, exitCode, err := cmd.Run("sh", "-c",
		fmt.Sprintf(`tar cf - -C "%s" .claude | docker exec -i %s tar xf - -C /home/agent/`, home, containerName))
	if err != nil {
		return fmt.Errorf("copy .claude failed: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("copy .claude exited %d: %s", exitCode, stderr)
	}

	// Rewrite hardcoded host home paths in settings.json so hooks resolve inside the container
	settingsPath := "/home/agent/.claude/settings.json"
	_, _, exitCode, err = cmd.Run("docker", "exec", containerName,
		"sed", "-i", fmt.Sprintf(`s|%s|/home/agent|g`, home), settingsPath)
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
		return nil
	}

	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return nil // file absent, noop
	}

	var hostClaude map[string]interface{}
	if err := json.Unmarshal(data, &hostClaude); err != nil {
		return nil // malformed, skip
	}

	mcpServers, ok := hostClaude["mcpServers"].(map[string]interface{})
	if !ok {
		return nil // no mcpServers section
	}

	projectEntry, ok := mcpServers[p.ProjectPath]
	if !ok {
		return nil // no entry for this project
	}

	reconstructed := map[string]interface{}{
		"hasCompletedOnboarding": true,
		"mcpServers": map[string]interface{}{
			p.ProjectPath: projectEntry,
		},
	}

	out, err := json.MarshalIndent(reconstructed, "", "  ")
	if err != nil {
		return fmt.Errorf("mcp: marshal ~/.claude.json: %w", err)
	}

	_, stderr, exitCode, err := p.Cmd.RunWithInput("docker",
		string(out),
		"exec", "-i", name,
		"sh", "-c", "cat > /home/agent/.claude.json")
	if err != nil || exitCode != 0 {
		return fmt.Errorf("mcp: write ~/.claude.json: %s", stderr)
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
	_, stderr, exitCode, err := cmd.Run("docker", "exec", containerName, "sh", "-c", script)
	if err != nil {
		return fmt.Errorf("inject idle notification hook: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("inject idle notification hook exited %d: %s", exitCode, stderr)
	}
	return nil
}

// ProvisionKeychainCredentials extracts credentials from macOS Keychain
// and writes them into the container.
func ProvisionKeychainCredentials(cmd Commander, containerName string) error {
	// Extract from macOS Keychain
	stdout, _, exitCode, err := cmd.Run("security", "find-generic-password",
		"-s", "Claude Code-credentials", "-w")
	if err != nil || exitCode != 0 {
		return fmt.Errorf("failed to read credentials from macOS Keychain. Make sure you are logged in: claude auth login")
	}

	credentials := stdout

	// Validate JSON structure
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(credentials), &parsed); err != nil {
		return fmt.Errorf("keychain credentials are not valid JSON. Re-run: claude auth login")
	}

	// Check for accessToken
	oauth, ok := parsed["claudeAiOauth"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("credentials missing claudeAiOauth. Re-run: claude auth login")
	}
	if _, ok := oauth["accessToken"].(string); !ok {
		return fmt.Errorf("credentials missing accessToken. Re-run: claude auth login")
	}

	// Write .credentials.json into container
	_, stderr, exitCode, err := cmd.RunWithInput("docker",
		credentials,
		"exec", "-i", containerName,
		"sh", "-c", "cat > /home/agent/.claude/.credentials.json && chmod 600 /home/agent/.claude/.credentials.json")
	if err != nil || exitCode != 0 {
		return fmt.Errorf("failed to provision credentials into container: %s", stderr)
	}

	// Write .claude.json (onboarding marker)
	claudeJSON, _ := json.MarshalIndent(map[string]bool{"hasCompletedOnboarding": true}, "", "  ")
	_, _, exitCode, err = cmd.RunWithInput("docker",
		string(claudeJSON),
		"exec", "-i", containerName,
		"sh", "-c", "cat > /home/agent/.claude.json")
	if err != nil || exitCode != 0 {
		return fmt.Errorf("failed to write .claude.json: %s", stderr)
	}

	return nil
}
