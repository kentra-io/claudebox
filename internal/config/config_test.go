package config

import (
	"strings"
	"testing"
)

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
	if cfg.Claude.Model != "sonnet" {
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
