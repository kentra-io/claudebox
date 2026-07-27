package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds the full claudebox configuration.
type Config struct {
	Image        string             `yaml:"image"`
	Resources    ResourcesConfig    `yaml:"resources"`
	Network      NetworkConfig      `yaml:"network"`
	Env          map[string]string  `yaml:"env"`
	Claude       ClaudeConfig       `yaml:"claude"`
	Provisioning ProvisioningConfig `yaml:"provisioning"`
	Docker       DockerConfig       `yaml:"docker"`
	Security     SecurityConfig     `yaml:"security"`
}

// SecurityConfig controls opt-in relaxations of the socket-proxy's sandbox
// enforcement. Every field here defaults to the strict (unchanged) behavior;
// operators must explicitly opt in per project.
type SecurityConfig struct {
	// AllowNestedBoxCreation permits an in-box `cb run` to create sibling
	// boxes: the socket-proxy will (a) allow claudebox.* labels on requests
	// from an already-running managed container, as long as any
	// claudebox.project-path label matches the requester's own project path
	// (it cannot forge a different project's identity), and (b) allow bind
	// mount sources outside the requester's project IF they are a subpath of
	// one of the requester's OWN existing mounts. This is non-escalating: a
	// sibling can only ever be handed host paths the requester already has
	// access to — no new host path is ever exposed. Default false — when
	// unset, the proxy's original strict checks (reject all claudebox.*
	// labels, bind mounts must be within the requester's own project) are
	// unchanged.
	AllowNestedBoxCreation *bool `yaml:"allow_nested_box_creation"`
}

// NestedBoxCreationAllowed returns true when AllowNestedBoxCreation is
// explicitly set to true.
func (s SecurityConfig) NestedBoxCreationAllowed() bool {
	return s.AllowNestedBoxCreation != nil && *s.AllowNestedBoxCreation
}

// DockerConfig controls Docker-specific behavior for agent containers.
type DockerConfig struct {
	Testcontainers *bool `yaml:"testcontainers"`
}

// TestcontainersEnabled returns true when Testcontainers is explicitly set to true.
func (d DockerConfig) TestcontainersEnabled() bool {
	return d.Testcontainers != nil && *d.Testcontainers
}

// ProvisioningConfig controls which context elements are provisioned into agent containers.
type ProvisioningConfig struct {
	// LegacyClaudeDir copies ~/.claude wholesale when true (backward-compatible default).
	// When false, use element-level provisioners listed in Elements.
	LegacyClaudeDir *bool `yaml:"legacy_claude_dir"`
	// BindClaudeDir bind-mounts the host's ~/.claude into the container instead of copying.
	// When true, takes precedence over LegacyClaudeDir.
	BindClaudeDir *bool    `yaml:"bind_claude_dir"`
	Elements      []string `yaml:"elements"`

	// ClaudeDirSource is the path to a caller-materialized `.claude` directory
	// (skills/, plugins/, settings.json, a role CLAUDE.md; NO credentials) that
	// becomes the box's entire ~/.claude — the per-agent provisioning seam for
	// Mode-B (Conductor-driven) agents (orchestration.md §8, agent-definition.md
	// §5.1/§11.3). When set, cb COPIES this dir into the container (writable,
	// container-local) instead of binding/copying the host ~/.claude, so NO
	// host-operator scope (global CLAUDE.md, commands/, agents/, daemon/session
	// state) leaks in; only .credentials.json is injected separately so the box
	// can authenticate. cb does NOT assemble the dir's contents — the caller
	// (orchestration / agent-def) materializes it, typically under the worktree.
	// Empty-by-default: unset means today's host-based provisioning, unchanged.
	ClaudeDirSource string `yaml:"claude_dir_source"`

	// ReadOnlyPaths lists paths (absolute, or relative to the project root)
	// that are bind-mounted read-only over the RW worktree mount — e.g. a
	// change's spec.md/tasks.md/declared test paths, so an agent cannot
	// tamper with what it is graded against (anti-reward-hacking guard,
	// orchestration.md §5.3/§8). Empty-by-default: no paths are made
	// read-only unless declared.
	ReadOnlyPaths []string `yaml:"readonly_paths"`

	// EnvAuth: in claude_dir_source mode, inject NO .credentials.json — the
	// box authenticates via a CLAUDE_CODE_OAUTH_TOKEN env var supplied per
	// `docker exec` by the caller (the orchestration daemon's long-lived
	// token). Harness issue #3: a copied session file forks a rotating
	// refresh token and dies in the refresh race.
	EnvAuth *bool `yaml:"env_auth"`
}

// HasClaudeDirSource reports whether a caller-materialized .claude source is
// configured (the per-agent provisioning mode).
func (p ProvisioningConfig) HasClaudeDirSource() bool {
	return p.ClaudeDirSource != ""
}

// IsBindMount returns true when BindClaudeDir is explicitly set to true.
func (p ProvisioningConfig) IsBindMount() bool {
	return p.BindClaudeDir != nil && *p.BindClaudeDir
}

// IsEnvAuth reports whether credentials injection is replaced by per-exec env auth.
func (p ProvisioningConfig) IsEnvAuth() bool { return p.EnvAuth != nil && *p.EnvAuth }

// IsLegacy returns true when LegacyClaudeDir is unset or explicitly true,
// and BindClaudeDir is not enabled.
func (p ProvisioningConfig) IsLegacy() bool {
	if p.IsBindMount() {
		return false
	}
	return p.LegacyClaudeDir == nil || *p.LegacyClaudeDir
}

type ResourcesConfig struct {
	CPUs      int    `yaml:"cpus"`
	Memory    string `yaml:"memory"`
	TmpfsSize string `yaml:"tmpfs_size"`
}

type NetworkConfig struct {
	ExposeHostPorts []int `yaml:"expose_host_ports"`
}

type ClaudeConfig struct {
	Model            string `yaml:"model"`
	MaxTurns         int    `yaml:"max_turns"`
	SystemPrompt     string `yaml:"system_prompt"`
	IdleNotification *bool  `yaml:"idle_notification"`
}

func boolPtr(b bool) *bool { return &b }

// Defaults returns the default configuration.
func Defaults() Config {
	bindTrue := true
	return Config{
		Image: "claudebox-agent:latest",
		Resources: ResourcesConfig{
			CPUs:      2,
			Memory:    "8g",
			TmpfsSize: "2g",
		},
		Network: NetworkConfig{
			ExposeHostPorts: []int{},
		},
		Env: map[string]string{},
		Claude: ClaudeConfig{
			Model:            "opus",
			MaxTurns:         50,
			SystemPrompt:     "",
			IdleNotification: boolPtr(true),
		},
		Provisioning: ProvisioningConfig{
			BindClaudeDir: &bindTrue,
		},
	}
}

// Load searches upward from dir for claudebox.yaml and returns the merged config.
// If dir is empty, uses the current working directory.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func Load(dir string, getenv ...func(string) string) (Config, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return Defaults(), nil
		}
	}

	path := findConfigFile(dir)
	if path == "" {
		return Defaults(), nil
	}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Defaults(), nil
		}
		return Defaults(), fmt.Errorf("opening config %s: %w", path, err)
	}
	defer f.Close()

	return LoadFrom(f, getenv...)
}

// LoadFrom reads a config from a reader and merges with defaults.
// Env values support host-environment interpolation via ${VAR} / $VAR
// syntax; see the expansion after the Env merge below.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func LoadFrom(r io.Reader, getenv ...func(string) string) (Config, error) {
	lookup := os.Getenv
	if len(getenv) > 0 && getenv[0] != nil {
		lookup = getenv[0]
	}
	cfg := Defaults()

	data, err := io.ReadAll(r)
	if err != nil {
		return cfg, err
	}

	// Parse into a partial struct to overlay on defaults
	var overlay Config
	if err := yaml.Unmarshal(data, &overlay); err != nil {
		return cfg, err
	}

	// Merge overlay onto defaults
	if overlay.Image != "" {
		cfg.Image = overlay.Image
	}
	if overlay.Resources.CPUs != 0 {
		cfg.Resources.CPUs = overlay.Resources.CPUs
	}
	if overlay.Resources.Memory != "" {
		cfg.Resources.Memory = overlay.Resources.Memory
	}
	if overlay.Resources.TmpfsSize != "" {
		cfg.Resources.TmpfsSize = overlay.Resources.TmpfsSize
	}
	if overlay.Network.ExposeHostPorts != nil {
		cfg.Network.ExposeHostPorts = overlay.Network.ExposeHostPorts
	}
	for k, v := range overlay.Env {
		cfg.Env[k] = v
	}
	// Expand host-environment references in env VALUES (keys are left as-is).
	// ${VAR} and $VAR are expanded via os.Expand using the injected lookup.
	// "$$" yields a literal "$": os.Expand parses it as the shell special
	// variable "$", which we intercept below so it never hits the lookup or
	// the missing-variable check.
	// A referenced variable that resolves to the empty string is treated as
	// unset and causes an error. NOTE: the injected lookup signature is
	// func(string) string, which cannot distinguish set-but-empty from unset,
	// so a variable deliberately set to "" is reported as missing.
	for k, v := range cfg.Env {
		if !strings.ContainsRune(v, '$') {
			continue
		}
		var missing string
		expanded := os.Expand(v, func(name string) string {
			if name == "$" {
				return "$"
			}
			val := lookup(name)
			if val == "" && missing == "" {
				missing = name
			}
			return val
		})
		if missing != "" {
			return cfg, fmt.Errorf("env %q: references unset variable %q", k, missing)
		}
		cfg.Env[k] = expanded
	}
	if overlay.Claude.Model != "" {
		cfg.Claude.Model = overlay.Claude.Model
	}
	if overlay.Claude.MaxTurns != 0 {
		cfg.Claude.MaxTurns = overlay.Claude.MaxTurns
	}
	if overlay.Claude.SystemPrompt != "" {
		cfg.Claude.SystemPrompt = overlay.Claude.SystemPrompt
	}
	if overlay.Claude.IdleNotification != nil {
		cfg.Claude.IdleNotification = overlay.Claude.IdleNotification
	}
	if overlay.Provisioning.LegacyClaudeDir != nil {
		cfg.Provisioning.LegacyClaudeDir = overlay.Provisioning.LegacyClaudeDir
	}
	if overlay.Provisioning.BindClaudeDir != nil {
		cfg.Provisioning.BindClaudeDir = overlay.Provisioning.BindClaudeDir
	}
	if overlay.Provisioning.Elements != nil {
		cfg.Provisioning.Elements = overlay.Provisioning.Elements
	}
	if overlay.Provisioning.ClaudeDirSource != "" {
		cfg.Provisioning.ClaudeDirSource = overlay.Provisioning.ClaudeDirSource
	}
	if overlay.Provisioning.ReadOnlyPaths != nil {
		cfg.Provisioning.ReadOnlyPaths = overlay.Provisioning.ReadOnlyPaths
	}
	if overlay.Provisioning.EnvAuth != nil {
		cfg.Provisioning.EnvAuth = overlay.Provisioning.EnvAuth
	}
	if overlay.Docker.Testcontainers != nil {
		cfg.Docker.Testcontainers = overlay.Docker.Testcontainers
	}
	if overlay.Security.AllowNestedBoxCreation != nil {
		cfg.Security.AllowNestedBoxCreation = overlay.Security.AllowNestedBoxCreation
	}

	return cfg, nil
}

// findConfigFile walks upward from dir looking for config files.
// At each level it checks .claudebox/config.yaml before claudebox.yaml.
func findConfigFile(dir string) string {
	return findConfigFileBounded(dir, "")
}

// findConfigFileBounded walks upward from dir looking for config files.
// If ceiling is non-empty, the walk stops before going above ceiling.
func findConfigFileBounded(dir, ceiling string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}

	absCeiling := ""
	if ceiling != "" {
		absCeiling, err = filepath.Abs(ceiling)
		if err != nil {
			return ""
		}
	}

	for {
		// Check .claudebox/config.yaml first
		candidate := filepath.Join(dir, ".claudebox", "config.yaml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		// Fall back to claudebox.yaml
		candidate = filepath.Join(dir, "claudebox.yaml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		if absCeiling != "" && dir == absCeiling {
			return ""
		}
		dir = parent
	}
}

// FindClaudeboxDir walks upward from dir looking for a .claudebox/ directory.
// Returns the parent directory containing .claudebox/ and true if found.
// If dir is empty, uses the current working directory.
func FindClaudeboxDir(dir string) (string, bool) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", false
		}
	}
	return findClaudeboxDirBounded(dir, "")
}

// findClaudeboxDirBounded walks upward from dir looking for a .claudebox/ directory.
// If ceiling is non-empty, the walk stops before going above ceiling.
func findClaudeboxDirBounded(dir, ceiling string) (string, bool) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}

	absCeiling := ""
	if ceiling != "" {
		absCeiling, err = filepath.Abs(ceiling)
		if err != nil {
			return "", false
		}
	}

	for {
		candidate := filepath.Join(absDir, ".claudebox")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return absDir, true
		}
		parent := filepath.Dir(absDir)
		if parent == absDir {
			return "", false
		}
		if absCeiling != "" && absDir == absCeiling {
			return "", false
		}
		absDir = parent
	}
}
