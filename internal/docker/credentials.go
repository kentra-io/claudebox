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

// InjectSessionCaptureHook installs a Claude Code Stop hook inside the container
// that copies the session JSONL transcript and writes metadata to $CLAUDEBOX_SESSIONS_DIR
// on task completion. Claude Code stores sessions as .jsonl files under
// ~/.claude/projects/<encoded-path>/; the hook finds the most recently modified
// one and copies it alongside a metadata JSON file.
func InjectSessionCaptureHook(cmd Commander, containerName string) error {
	// The hook command is a self-contained shell script that:
	// 1. Finds the newest .jsonl session file in ~/.claude/projects/*/
	// 2. Writes a metadata header line + the session transcript to a single .jsonl
	hookCmd := `if [ -n "$CLAUDEBOX_SESSIONS_DIR" ]; then mkdir -p "$CLAUDEBOX_SESSIONS_DIR"; wt=${CLAUDEBOX_WORKTREE:-main}; out="$CLAUDEBOX_SESSIONS_DIR/$(date -u +%Y%m%d-%H%M%S)-${wt}.jsonl"; newest=$(find /home/agent/.claude/projects -name '*.jsonl' -not -name 'history.jsonl' -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2-); if [ -n "$newest" ] && [ -f "$newest" ]; then echo "{\"worktree\":\"$wt\",\"timestamp\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}" > "$out" && cat "$newest" >> "$out"; fi; fi`

	// Write hookCmd to a temp file via heredoc, then use jq --rawfile to read it.
	// This avoids shell quoting issues (hookCmd contains single quotes and $variables).
	// The heredoc delimiter is quoted ('CBHOOK') to prevent shell expansion of $variables.
	script := fmt.Sprintf(`s=/home/agent/.claude/settings.json
mkdir -p /home/agent/.claude
[ -f "$s" ] || echo '{}' > "$s"
cat > /tmp/.cb_hook <<'CBHOOK'
%s
CBHOOK
jq --rawfile cmd /tmp/.cb_hook '.hooks.Stop = (.hooks.Stop // []) + [{"matcher":"","hooks":[{"type":"command","command":($cmd | rtrimstr("\n"))}]}]' "$s" > /tmp/.cb_sc && mv /tmp/.cb_sc "$s"
rm -f /tmp/.cb_hook`, hookCmd)

	if err := runDocker(cmd, "exec", containerName, "sh", "-c", script); err != nil {
		return fmt.Errorf("inject session capture hook: %w", err)
	}
	return nil
}

// InjectContinuousLearningHooks installs PreToolUse and PostToolUse hooks
// inside the container that capture tool-use observations for the continuous
// learning system. It also creates the learning directory structure and a
// config.json with the observer enabled.
func InjectContinuousLearningHooks(cmd Commander, containerName, projectPath string) error {
	// The observe.sh script path inside the container (project is bind-mounted at its original path).
	observeScript := projectPath + "/.claude/skills/continuous-learning/hooks/observe.sh"

	// 1. Wire PreToolUse + PostToolUse hooks into settings.json using jq.
	//    The hook command is passed via --arg to avoid shell injection.
	hookScript := fmt.Sprintf(`s=/home/agent/.claude/settings.json
mkdir -p /home/agent/.claude
[ -f "$s" ] || echo '{}' > "$s"
jq --arg pre 'bash %s pre' --arg post 'bash %s post' '
  .hooks.PreToolUse = (.hooks.PreToolUse // []) + [{"matcher":"","hooks":[{"type":"command","command":$pre}]}] |
  .hooks.PostToolUse = (.hooks.PostToolUse // []) + [{"matcher":"","hooks":[{"type":"command","command":$post}]}]
' "$s" > /tmp/.cb_cl && mv /tmp/.cb_cl "$s"`, observeScript, observeScript)

	if err := runDocker(cmd, "exec", containerName, "sh", "-c", hookScript); err != nil {
		return fmt.Errorf("inject continuous learning hooks: %w", err)
	}

	// 2. Create the learning directory structure and config.
	return SetupContinuousLearningDirs(cmd, containerName, projectPath)
}

// SetupContinuousLearningDirs creates the learning directory structure and
// config.json with the observer enabled. This can be called independently
// of hook injection (e.g., in bind-mount mode where the host settings.json
// already has hooks configured).
func SetupContinuousLearningDirs(cmd Commander, containerName, projectPath string) error {
	learningDir := projectPath + "/.claude/learning"
	setupScript := fmt.Sprintf(`mkdir -p %s/instincts/personal %s/instincts/inherited %s/observations.archive %s/evolved/skills %s/evolved/commands %s/evolved/agents
cat > %s/config.json <<'EOF'
{
  "version": "2.2",
  "observer": {
    "enabled": true,
    "run_interval_minutes": 5,
    "min_observations_to_analyze": 20
  },
  "retroactive": {
    "sessions_dir": ".claude/sessions",
    "batch_size": 10,
    "min_user_messages": 3,
    "max_extract_chars": 30000
  }
}
EOF`, learningDir, learningDir, learningDir, learningDir, learningDir, learningDir, learningDir)

	if err := runDocker(cmd, "exec", containerName, "sh", "-c", setupScript); err != nil {
		return fmt.Errorf("setup continuous learning dirs: %w", err)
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

	// Check token expiration
	if expiresAt, ok := oauth["expiresAt"].(string); ok {
		if t, err := time.Parse(time.RFC3339, expiresAt); err == nil && time.Now().After(t) {
			return fmt.Errorf("access token expired at %s. Re-run: claude auth login", expiresAt)
		}
	}

	// Write .credentials.json into container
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
