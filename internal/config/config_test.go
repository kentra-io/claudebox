package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindConfigFilePrefersClaudeboxDir(t *testing.T) {
	tmp := t.TempDir()
	claudeboxDir := filepath.Join(tmp, ".claudebox")
	os.MkdirAll(claudeboxDir, 0o755)
	os.WriteFile(filepath.Join(claudeboxDir, "config.yaml"), []byte("image: project-image:latest"), 0o644)
	os.WriteFile(filepath.Join(tmp, "claudebox.yaml"), []byte("image: root-image:latest"), 0o644)

	got := findConfigFile(tmp)
	if got != filepath.Join(claudeboxDir, "config.yaml") {
		t.Fatalf("expected .claudebox/config.yaml, got %q", got)
	}
}

func TestFindConfigFileFallsBackToClaudeboxYaml(t *testing.T) {
	tmp := t.TempDir()
	os.WriteFile(filepath.Join(tmp, "claudebox.yaml"), []byte("image: root-image:latest"), 0o644)

	got := findConfigFile(tmp)
	if got != filepath.Join(tmp, "claudebox.yaml") {
		t.Fatalf("expected claudebox.yaml, got %q", got)
	}
}

func TestFindConfigFileWalksUp(t *testing.T) {
	tmp := t.TempDir()
	subdir := filepath.Join(tmp, "sub", "dir")
	os.MkdirAll(subdir, 0o755)
	os.WriteFile(filepath.Join(tmp, "claudebox.yaml"), []byte("image: root-image:latest"), 0o644)

	got := findConfigFile(subdir)
	if got != filepath.Join(tmp, "claudebox.yaml") {
		t.Fatalf("expected to find claudebox.yaml in parent, got %q", got)
	}
}

func TestFindConfigFileNotFound(t *testing.T) {
	tmp := t.TempDir()
	// Use bounded search so we don't escape the temp dir and find project config
	got := findConfigFileBounded(tmp, tmp)
	if got != "" {
		t.Fatalf("expected empty string when no config found, got %q", got)
	}
}

func TestFindClaudeboxDir(t *testing.T) {
	tmp := t.TempDir()
	subdir := filepath.Join(tmp, "sub", "dir")
	os.MkdirAll(subdir, 0o755)
	os.MkdirAll(filepath.Join(tmp, ".claudebox"), 0o755)

	projectRoot, found := FindClaudeboxDir(subdir)
	if !found {
		t.Fatal("expected to find .claudebox dir")
	}
	if projectRoot != tmp {
		t.Fatalf("expected project root %q, got %q", tmp, projectRoot)
	}
}

func TestFindClaudeboxDirAtSameLevel(t *testing.T) {
	tmp := t.TempDir()
	os.MkdirAll(filepath.Join(tmp, ".claudebox"), 0o755)

	projectRoot, found := FindClaudeboxDir(tmp)
	if !found {
		t.Fatal("expected to find .claudebox dir at same level")
	}
	if projectRoot != tmp {
		t.Fatalf("expected project root %q, got %q", tmp, projectRoot)
	}
}

func TestFindClaudeboxDirNotFound(t *testing.T) {
	tmp := t.TempDir()
	// Use bounded search so we don't escape the temp dir and find ~/.claudebox
	_, found := findClaudeboxDirBounded(tmp, tmp)
	if found {
		t.Fatal("expected not to find .claudebox dir")
	}
}

func TestFindClaudeboxDirIgnoresFile(t *testing.T) {
	tmp := t.TempDir()
	// Write a file named .claudebox (not a directory) — should not match
	os.WriteFile(filepath.Join(tmp, ".claudebox"), []byte("not a dir"), 0o644)

	// Use bounded search so we don't escape the temp dir and find ~/.claudebox
	_, found := findClaudeboxDirBounded(tmp, tmp)
	if found {
		t.Fatal("expected not to find .claudebox when it is a file, not a dir")
	}
}

// Ensure LoadFrom still works correctly with .claudebox/config.yaml content
func TestLoadFromClaudeboxDirConfig(t *testing.T) {
	yaml := `
claude:
  model: opus
  max_turns: 100
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Claude.Model != "opus" {
		t.Fatalf("model = %q", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns != 100 {
		t.Fatalf("max_turns = %d", cfg.Claude.MaxTurns)
	}
	// Defaults preserved
	if cfg.Image != "claudebox-agent:latest" {
		t.Fatalf("image should remain default, got %q", cfg.Image)
	}
}

func TestDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.Image != "claudebox-agent:latest" {
		t.Fatalf("default image = %q", cfg.Image)
	}
	if cfg.Resources.CPUs != 2 {
		t.Fatalf("default cpus = %d", cfg.Resources.CPUs)
	}
	if cfg.Resources.Memory != "8g" {
		t.Fatalf("default memory = %q", cfg.Resources.Memory)
	}
	if cfg.Resources.TmpfsSize != "2g" {
		t.Fatalf("default tmpfs = %q", cfg.Resources.TmpfsSize)
	}
	if cfg.Claude.Model != "opus" {
		t.Fatalf("default model = %q", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns != 50 {
		t.Fatalf("default max_turns = %d", cfg.Claude.MaxTurns)
	}
}

func TestLoadFromEmpty(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	// Should be all defaults
	if cfg.Image != "claudebox-agent:latest" {
		t.Fatalf("expected default image, got %q", cfg.Image)
	}
}

func TestLoadFromPartialOverride(t *testing.T) {
	yaml := `
image: custom-image:v2
resources:
  cpus: 4
claude:
  model: opus
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Image != "custom-image:v2" {
		t.Fatalf("image = %q", cfg.Image)
	}
	if cfg.Resources.CPUs != 4 {
		t.Fatalf("cpus = %d", cfg.Resources.CPUs)
	}
	// Non-overridden fields keep defaults
	if cfg.Resources.Memory != "8g" {
		t.Fatalf("memory should remain default, got %q", cfg.Resources.Memory)
	}
	if cfg.Claude.Model != "opus" {
		t.Fatalf("model = %q", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns != 50 {
		t.Fatalf("max_turns should remain default, got %d", cfg.Claude.MaxTurns)
	}
}

func TestLoadFromFull(t *testing.T) {
	yaml := `
image: my-image:latest
resources:
  cpus: 8
  memory: 16g
  tmpfs_size: 4g
network:
  expose_host_ports: [3000, 5432]
env:
  NODE_ENV: production
  DEBUG: "true"
claude:
  model: opus
  max_turns: 100
  system_prompt: "You are a helper."
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Image != "my-image:latest" {
		t.Fatalf("image = %q", cfg.Image)
	}
	if cfg.Resources.CPUs != 8 {
		t.Fatalf("cpus = %d", cfg.Resources.CPUs)
	}
	if cfg.Resources.Memory != "16g" {
		t.Fatalf("memory = %q", cfg.Resources.Memory)
	}
	if cfg.Resources.TmpfsSize != "4g" {
		t.Fatalf("tmpfs = %q", cfg.Resources.TmpfsSize)
	}
	if len(cfg.Network.ExposeHostPorts) != 2 {
		t.Fatalf("ports = %v", cfg.Network.ExposeHostPorts)
	}
	if cfg.Env["NODE_ENV"] != "production" {
		t.Fatalf("env = %v", cfg.Env)
	}
	if cfg.Claude.Model != "opus" {
		t.Fatalf("model = %q", cfg.Claude.Model)
	}
	if cfg.Claude.MaxTurns != 100 {
		t.Fatalf("max_turns = %d", cfg.Claude.MaxTurns)
	}
	if cfg.Claude.SystemPrompt != "You are a helper." {
		t.Fatalf("system_prompt = %q", cfg.Claude.SystemPrompt)
	}
}

func TestLoadFromIdleNotificationFalse(t *testing.T) {
	yaml := `
claude:
  idle_notification: false
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Claude.IdleNotification == nil {
		t.Fatal("IdleNotification should be non-nil")
	}
	if *cfg.Claude.IdleNotification {
		t.Fatal("IdleNotification should be false when explicitly set")
	}
}

func TestProvisioningDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.Provisioning.BindClaudeDir == nil {
		t.Fatal("BindClaudeDir should be non-nil in defaults")
	}
	if !*cfg.Provisioning.BindClaudeDir {
		t.Fatal("BindClaudeDir should be true in defaults")
	}
	if !cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be true in defaults")
	}
	if cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be false in defaults (bind-mount takes precedence)")
	}
}

func TestIsLegacyNilPointer(t *testing.T) {
	p := ProvisioningConfig{}
	if !p.IsLegacy() {
		t.Fatal("IsLegacy() should be true when LegacyClaudeDir is nil")
	}
}

func TestIsLegacyExplicitFalse(t *testing.T) {
	f := false
	p := ProvisioningConfig{LegacyClaudeDir: &f}
	if p.IsLegacy() {
		t.Fatal("IsLegacy() should be false when LegacyClaudeDir is explicitly false")
	}
}

func TestLoadFromEnvMerge(t *testing.T) {
	yaml := `
env:
  NEW_VAR: new_value
  OVERRIDE: child_value
`
	// Pre-populate defaults with env vars to verify merge behavior.
	// LoadFrom starts from Defaults() which has an empty env map,
	// so we test that overlay entries are added (not that defaults survive).
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env["NEW_VAR"] != "new_value" {
		t.Fatalf("NEW_VAR = %q", cfg.Env["NEW_VAR"])
	}
	if cfg.Env["OVERRIDE"] != "child_value" {
		t.Fatalf("OVERRIDE = %q", cfg.Env["OVERRIDE"])
	}
}

func TestLoadFromEnvMergePreservesDefaults(t *testing.T) {
	// Simulate a scenario where Defaults() has env vars and overlay adds more.
	// We can't easily inject defaults, but we can verify that when overlay.Env
	// is nil (no env key in YAML), defaults are preserved.
	yaml := `
image: custom:latest
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	// Defaults() has empty map, so length should be 0
	if len(cfg.Env) != 0 {
		t.Fatalf("expected empty env when not set in overlay, got %v", cfg.Env)
	}
}

func TestLoadFromEnvInterpolation(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		want    map[string]string
		wantErr string
	}{
		{
			name: "braced var set",
			yaml: "env:\n  TOKEN: ${GH_TOKEN}\n",
			env:  map[string]string{"GH_TOKEN": "secret123"},
			want: map[string]string{"TOKEN": "secret123"},
		},
		{
			name: "braceless var set",
			yaml: "env:\n  TOKEN: $GH_TOKEN\n",
			env:  map[string]string{"GH_TOKEN": "secret123"},
			want: map[string]string{"TOKEN": "secret123"},
		},
		{
			name:    "unset var errors",
			yaml:    "env:\n  GH_TOKEN: ${KENTRA_BOT_GH_TOKEN}\n",
			env:     map[string]string{},
			wantErr: `env "GH_TOKEN": references unset variable "KENTRA_BOT_GH_TOKEN"`,
		},
		{
			name: "literal value unchanged",
			yaml: "env:\n  NODE_ENV: production\n",
			env:  map[string]string{},
			want: map[string]string{"NODE_ENV": "production"},
		},
		{
			name: "mixed prefix and suffix",
			yaml: "env:\n  URL: prefix-${HOST}-suffix\n",
			env:  map[string]string{"HOST": "example.com"},
			want: map[string]string{"URL": "prefix-example.com-suffix"},
		},
		{
			name: "aliasing same source var",
			yaml: "env:\n  A: ${SRC}\n  B: ${SRC}\n",
			env:  map[string]string{"SRC": "shared"},
			want: map[string]string{"A": "shared", "B": "shared"},
		},
		{
			name: "double dollar literal",
			yaml: "env:\n  PRICE: $$5\n",
			env:  map[string]string{},
			want: map[string]string{"PRICE": "$5"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(k string) string { return tt.env[k] }
			cfg, err := LoadFrom(strings.NewReader(tt.yaml), lookup)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error %q, got nil", tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Fatalf("error = %q, want %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for k, want := range tt.want {
				if cfg.Env[k] != want {
					t.Fatalf("env[%q] = %q, want %q", k, cfg.Env[k], want)
				}
			}
		})
	}
}

func TestLoadFromProvisioningLegacyFalse(t *testing.T) {
	yaml := `
provisioning:
  legacy_claude_dir: false
  elements: [mcp_servers]
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be false")
	}
	if len(cfg.Provisioning.Elements) != 1 || cfg.Provisioning.Elements[0] != "mcp_servers" {
		t.Fatalf("Elements = %v", cfg.Provisioning.Elements)
	}
	// Other fields keep defaults
	if cfg.Image != "claudebox-agent:latest" {
		t.Fatalf("image should remain default, got %q", cfg.Image)
	}
}

func TestLoadFromProvisioningClaudeDirSourceAndReadOnlyPaths(t *testing.T) {
	yaml := `
provisioning:
  claude_dir_source: /work/.worktrees/change-a/.agent-claude
  readonly_paths: [spec.md, tasks.md, tests/contract_test.go]
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provisioning.ClaudeDirSource != "/work/.worktrees/change-a/.agent-claude" {
		t.Fatalf("ClaudeDirSource = %q", cfg.Provisioning.ClaudeDirSource)
	}
	if !cfg.Provisioning.HasClaudeDirSource() {
		t.Fatal("HasClaudeDirSource() should be true when set")
	}
	wantPaths := []string{"spec.md", "tasks.md", "tests/contract_test.go"}
	if len(cfg.Provisioning.ReadOnlyPaths) != len(wantPaths) {
		t.Fatalf("ReadOnlyPaths = %v", cfg.Provisioning.ReadOnlyPaths)
	}
	for i, want := range wantPaths {
		if cfg.Provisioning.ReadOnlyPaths[i] != want {
			t.Fatalf("ReadOnlyPaths[%d] = %q, want %q", i, cfg.Provisioning.ReadOnlyPaths[i], want)
		}
	}
}

func TestLoadFromProvisioningClaudeDirSourceNotSetDefaultsEmpty(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provisioning.ClaudeDirSource != "" {
		t.Fatalf("ClaudeDirSource should default empty, got %q", cfg.Provisioning.ClaudeDirSource)
	}
	if cfg.Provisioning.HasClaudeDirSource() {
		t.Fatal("HasClaudeDirSource() should be false when unset")
	}
	if cfg.Provisioning.ReadOnlyPaths != nil {
		t.Fatalf("ReadOnlyPaths should default nil, got %v", cfg.Provisioning.ReadOnlyPaths)
	}
}

func TestLoadFromProvisioningEnvAuthTrue(t *testing.T) {
	yaml := `
provisioning:
  claude_dir_source: /x
  env_auth: true
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Provisioning.IsEnvAuth() {
		t.Fatal("env_auth: true not parsed")
	}
}

func TestLoadFromProvisioningEnvAuthNotSetDefaultsFalse(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provisioning.IsEnvAuth() {
		t.Fatal("env_auth must default to false")
	}
	if Defaults().Provisioning.IsEnvAuth() {
		t.Fatal("env_auth must default to false")
	}
}

func TestLoadFromProvisioningNotSet(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	// Default is now bind-mount mode
	if !cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be true when provisioning not set in YAML")
	}
	if cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be false when bind-mount is the default")
	}
}

func TestLoadFromProvisioningElementsOnly(t *testing.T) {
	yaml := `
provisioning:
  elements: [mcp_servers]
`
	// bind_claude_dir not in YAML → overlay pointer is nil → merge keeps default true
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be true when bind_claude_dir not set in YAML")
	}
}

func TestLoadFromProvisioningExplicitLegacy(t *testing.T) {
	yaml := `
provisioning:
  legacy_claude_dir: true
  bind_claude_dir: false
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be false when explicitly disabled")
	}
	if !cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be true when explicitly set")
	}
}

func TestDockerTestcontainersEnabled(t *testing.T) {
	tests := []struct {
		name     string
		config   DockerConfig
		expected bool
	}{
		{"nil (default)", DockerConfig{}, false},
		{"explicit false", DockerConfig{Testcontainers: boolPtr(false)}, false},
		{"explicit true", DockerConfig{Testcontainers: boolPtr(true)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.TestcontainersEnabled(); got != tt.expected {
				t.Fatalf("TestcontainersEnabled() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestLoadFromDockerTestcontainersTrue(t *testing.T) {
	yaml := `
docker:
  testcontainers: true
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Docker.TestcontainersEnabled() {
		t.Fatal("TestcontainersEnabled() should be true")
	}
}

func TestLoadFromDockerTestcontainersFalse(t *testing.T) {
	yaml := `
docker:
  testcontainers: false
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Docker.TestcontainersEnabled() {
		t.Fatal("TestcontainersEnabled() should be false when explicitly set to false")
	}
}

func TestLoadFromDockerNotSet(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Docker.TestcontainersEnabled() {
		t.Fatal("TestcontainersEnabled() should be false when docker section not set")
	}
}

func TestLoadFromDockerOverlay(t *testing.T) {
	yaml := `
docker:
  testcontainers: true
image: custom:latest
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Image != "custom:latest" {
		t.Fatalf("image = %q", cfg.Image)
	}
	if !cfg.Docker.TestcontainersEnabled() {
		t.Fatal("TestcontainersEnabled() should be true")
	}
	// Other defaults preserved
	if cfg.Resources.CPUs != 2 {
		t.Fatalf("cpus should remain default, got %d", cfg.Resources.CPUs)
	}
}

func TestIsBindMount(t *testing.T) {
	tests := []struct {
		name     string
		config   ProvisioningConfig
		expected bool
	}{
		{"nil (default)", ProvisioningConfig{}, false},
		{"explicit false", ProvisioningConfig{BindClaudeDir: boolPtr(false)}, false},
		{"explicit true", ProvisioningConfig{BindClaudeDir: boolPtr(true)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.IsBindMount(); got != tt.expected {
				t.Fatalf("IsBindMount() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestBindMountOverridesLegacy(t *testing.T) {
	// When bind_claude_dir is true, IsLegacy() should return false
	// even if legacy_claude_dir is also true.
	legacyTrue := true
	bindTrue := true
	p := ProvisioningConfig{LegacyClaudeDir: &legacyTrue, BindClaudeDir: &bindTrue}
	if p.IsLegacy() {
		t.Fatal("IsLegacy() should be false when BindClaudeDir is true")
	}
	if !p.IsBindMount() {
		t.Fatal("IsBindMount() should be true")
	}
}

func TestLoadFromBindClaudeDirTrue(t *testing.T) {
	yaml := `
provisioning:
  bind_claude_dir: true
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be true")
	}
	if cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be false when bind_claude_dir is true")
	}
}

func TestLoadFromBindClaudeDirNotSet(t *testing.T) {
	// When bind_claude_dir is not in the YAML, the default (true) is preserved.
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Provisioning.IsBindMount() {
		t.Fatal("IsBindMount() should be true (default)")
	}
	if cfg.Provisioning.IsLegacy() {
		t.Fatal("IsLegacy() should be false when bind-mount is the default")
	}
}

func TestSecurityNestedBoxCreationAllowed(t *testing.T) {
	tests := []struct {
		name     string
		config   SecurityConfig
		expected bool
	}{
		{"nil (default)", SecurityConfig{}, false},
		{"explicit false", SecurityConfig{AllowNestedBoxCreation: boolPtr(false)}, false},
		{"explicit true", SecurityConfig{AllowNestedBoxCreation: boolPtr(true)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.NestedBoxCreationAllowed(); got != tt.expected {
				t.Fatalf("NestedBoxCreationAllowed() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestLoadFromAllowNestedBoxCreationTrue(t *testing.T) {
	yaml := `
security:
  allow_nested_box_creation: true
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Security.NestedBoxCreationAllowed() {
		t.Fatal("NestedBoxCreationAllowed() should be true")
	}
}

func TestLoadFromAllowNestedBoxCreationFalse(t *testing.T) {
	yaml := `
security:
  allow_nested_box_creation: false
`
	cfg, err := LoadFrom(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.NestedBoxCreationAllowed() {
		t.Fatal("NestedBoxCreationAllowed() should be false when explicitly set to false")
	}
}

func TestLoadFromSecurityNotSet(t *testing.T) {
	cfg, err := LoadFrom(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Security.NestedBoxCreationAllowed() {
		t.Fatal("NestedBoxCreationAllowed() should be false when security section not set")
	}
}

func TestDefaultsSecurityNestedBoxCreationDisallowed(t *testing.T) {
	cfg := Defaults()
	if cfg.Security.NestedBoxCreationAllowed() {
		t.Fatal("Defaults() should not allow nested box creation")
	}
}
