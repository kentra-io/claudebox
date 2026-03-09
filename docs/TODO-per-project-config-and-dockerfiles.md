# Per-Project Config and Custom Dockerfiles — TODO

## Context

Projects using claudebox often need project-specific tooling inside the agent container (e.g., Go toolchain for a Go project, Python for a Python project). Currently the agent image is a single shared `claudebox-agent:latest` with no project-level customization. Config also lives at the project root as `claudebox.yaml` with no dedicated directory.

This feature introduces:
1. A `.claudebox/` directory convention per project
2. `.claudebox/config.yaml` for project-scoped configuration
3. `.claudebox/Dockerfile` to extend the base agent image with project-specific tools
4. `cb build` auto-detects `.claudebox/Dockerfile` and builds a project-specific image
5. `cb run` auto-selects the project image when `.claudebox/Dockerfile` exists

## Design Decisions

- Config file: `.claudebox/config.yaml` (same YAML format as existing `claudebox.yaml`)
- Registry: tag locally only — no push, project Dockerfile uses `FROM claudebox-agent:latest`
- `cb build` auto-detects and builds project image when run from a project directory
- Backward-compatible: existing `claudebox.yaml` files still work

## User Workflow

```
# In any project:
mkdir .claudebox
cat > .claudebox/Dockerfile <<'EOF'
FROM claudebox-agent:latest
RUN apt-get update && apt-get install -y golang-go
EOF

cb build    # builds claudebox-project-<hash>:latest
cb run      # auto-uses project image
```

Optional project config:
```yaml
# .claudebox/config.yaml
claude:
  model: opus
  max_turns: 100
```

## Implementation

### 1. `internal/config/config.go` — Config search + FindClaudeboxDir

**Update `findConfigFile()`** to check `.claudebox/config.yaml` before `claudebox.yaml` at each level:
```go
// at each dir level:
// 1. filepath.Join(dir, ".claudebox", "config.yaml")
// 2. filepath.Join(dir, "claudebox.yaml")
```

**Add `FindClaudeboxDir(dir string) (projectRoot string, found bool)`:**
- Walks up from dir (or cwd if empty) looking for a `.claudebox/` directory
- Returns (projectRoot, true) where projectRoot is the parent of `.claudebox/`
- Used by build and run commands to locate `.claudebox/Dockerfile`

### 2. `internal/naming/naming.go` — Project image name

**Add `ProjectImageName(projectPath string) string`:**
```go
// Returns "claudebox-project-<sha256(projectPath)[:12]>:latest"
// Uses projectPath only (not worktree) — all worktrees share the same image
func ProjectImageName(projectPath string) string {
    h := sha256.Sum256([]byte(projectPath))
    return "claudebox-project-" + fmt.Sprintf("%x", h)[:12] + ":latest"
}
```

### 3. `main.go` — Build dispatch

Update the `"build"` case to detect project vs base build:
```go
case "build":
    if projectRoot, found := config.FindClaudeboxDir(""); found {
        dockerfile := filepath.Join(projectRoot, ".claudebox", "Dockerfile")
        if _, err := os.Stat(dockerfile); err == nil {
            return cmd.BuildProjectImageCommand(realCmd(), projectRoot)
        }
    }
    root := findClaudeboxRoot()
    return cmd.BuildCommand(realCmd(), root)
```

### 4. `internal/cmd/build.go` — BuildProjectImageCommand

**Add `BuildProjectImageCommand(cmd docker.Commander, projectRoot string) int`:**
- Computes `imageName := naming.ProjectImageName(projectRoot)`
- Calls `docker.BuildImage(cmd, projectRoot, filepath.Join(projectRoot, ".claudebox", "Dockerfile"), imageName)`
- Prints `Building project image <name>...` and `Build complete.`

### 5. `internal/cmd/run.go` — Auto-select project image

After loading config, before using `cfg.Image`:
```go
// Auto-select project image if .claudebox/Dockerfile exists and user hasn't overridden image
if cfg.Image == config.Defaults().Image {
    if projectRoot, found := config.FindClaudeboxDir(""); found {
        if _, err := os.Stat(filepath.Join(projectRoot, ".claudebox", "Dockerfile")); err == nil {
            cfg.Image = naming.ProjectImageName(projectRoot)
        }
    }
}
```

## Critical Files

| File | Change |
|------|--------|
| `internal/config/config.go` | `findConfigFile()` + new `FindClaudeboxDir()` |
| `internal/naming/naming.go` | New `ProjectImageName()` |
| `main.go` | Build dispatch logic |
| `internal/cmd/build.go` | New `BuildProjectImageCommand()` |
| `internal/cmd/run.go` | Auto-select project image |

## Tests Required

- `findConfigFile()` finds `.claudebox/config.yaml` before `claudebox.yaml`
- `FindClaudeboxDir()` walks up correctly, returns false at filesystem root
- `ProjectImageName()` produces stable, deterministic output
- `RunCommand` uses project image when `.claudebox/Dockerfile` present
- `BuildProjectImageCommand` calls `docker.BuildImage` with correct args

## Status

- [ ] `internal/config/config.go` updated (partially done — `findConfigFile` and `FindClaudeboxDir` edits applied, but `make test` not confirmed yet)
- [ ] `internal/naming/naming.go` — `ProjectImageName()` not yet added
- [ ] `internal/cmd/build.go` — `BuildProjectImageCommand()` not yet added
- [ ] `main.go` — build dispatch not yet updated
- [ ] `internal/cmd/run.go` — auto-select not yet added
- [ ] Tests not yet written
- [ ] `make test` passing
- [ ] `make build` passing
