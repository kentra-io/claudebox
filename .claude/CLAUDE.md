# Claudebox Architecture

## Overview
Standalone CLI (`cb`/`claudebox`) + Docker socket proxy + base container image for running Claude Code in sandboxed Docker containers. Written in Go — single static binary, no runtime dependencies.

## Directory: `claudebox/`

```
main.go                        # Entrypoint: arg parsing, command dispatch
go.mod / go.sum                # Module: github.com/swarmhq/claudebox
Makefile                       # build, test, test-e2e, images, install, clean
internal/
  config/config.go             # Config struct, Load, LoadFrom, defaults, YAML merge
  docker/client.go             # Commander interface (abstracts exec.Command) + MockCommander
  docker/container.go          # CreateContainer, DestroyContainer, ListContainers, IsRunning
  docker/proxy.go              # EnsureSocketProxy (exact regex flags)
  docker/network.go            # EnsureNetwork
  docker/image.go              # EnsureImage, BuildImage
  docker/credentials.go        # CopyClaudeDir, ProvisionKeychainCredentials
  naming/naming.go             # ContainerName, ComposePrefix, DetectWorktree
  cmd/run.go                   # RunCommand orchestration
  cmd/shell.go                 # ShellCommand
  cmd/attach.go                # AttachCommand
  cmd/list.go                  # ListCommand
  cmd/destroy.go               # DestroyCommand
  cmd/build.go                 # BuildCommand
  cmd/worktree.go              # WorktreeCommand
proxy/                         # Go patches for wollomatic/socket-proxy (separate go.mod, built in Docker)
container/                     # Agent Dockerfile + bridge scripts
test/e2e/                      # Go E2E tests (separate go.mod)
```

### Proxy (`proxy/`)
- 6 Go files + Dockerfile, fork of wollomatic/socket-proxy
- Has its own `go.mod` to exclude from parent module (files are copied into Docker build, not compiled locally)
- Labels: `claudebox.project-path`, `claudebox.compose-prefix`, `claudebox.worktree`, `claudebox.managed`
- Image: `claudebox-socket-proxy:latest`
- **visibility.go**: worktree-scoped isolation via `-worktreevisibility` flag
- Pipeline: IP allowlist → method/path regex → checkBindMounts → checkUnsafeRestrictions → stripPortBindings → rewriteContainerNames → filterWorktreeVisibility → proxy

### Container Image (`container/`)
- `Dockerfile`: Ubuntu 24.04, Node 22, Docker CLI+Compose, Claude Code CLI, socat, jq, ripgrep, git, build-essential
- `dcompose-bridge`: connects agent to compose networks + socat forwarding (env: `CLAUDEBOX_CONTAINER_NAME`)
- `docker-compose-wrapper`: intercepts `docker compose up` → auto-runs dcompose-bridge
- Image: `claudebox-agent:latest`
- Entrypoint: `tail -f /dev/null` (persistent, commands via `docker exec`)
- User: `agent` UID 501:20

### CLI (Go, root package)
- Single dep: `gopkg.in/yaml.v3`
- All Docker/OS commands go through `Commander` interface for testability

#### Commands
| Command | File | What it does |
|---|---|---|
| `cb run` | `internal/cmd/run.go` | Ensure infra → create/reuse container → start claude session |
| `cb shell` | `internal/cmd/shell.go` | Interactive bash in container |
| `cb attach` | `internal/cmd/attach.go` | `claude --resume` in container |
| `cb list` | `internal/cmd/list.go` | List managed containers |
| `cb destroy [name]` | `internal/cmd/destroy.go` | Remove container |
| `cb build` | `internal/cmd/build.go` | Build proxy + agent images |
| `cb worktree create <branch>` | `internal/cmd/worktree.go` | Git worktree helper |

#### Key Design: Commander Interface
```go
type Commander interface {
    Run(name string, args ...string) (stdout, stderr string, exitCode int, err error)
    RunWithInput(name string, input string, args ...string) (stdout, stderr string, exitCode int, err error)
    RunPassthrough(name string, args ...string) error
    RunInteractive(name string, args ...string) int
}
```
`RealCommander` shells out via `os/exec`. `MockCommander` records calls for unit tests.

#### Config (`claudebox.yaml`)
```yaml
image: claudebox-agent:latest
resources: { cpus: 2, memory: 8g, tmpfs_size: 2g }
network: { expose_host_ports: [] }
env: {}
claude: { model: sonnet, max_turns: 50, system_prompt: "" }
```

## Container Naming
`claudebox-<sha256(projectPath:worktree)[:12]>` — deterministic from project path + worktree name.

## Status
- CLI compiles cleanly, all unit tests pass
- **NOT YET TESTED**: Docker image builds, proxy startup, `cb run` e2e, compose bridge, worktree isolation
- Host network isolation documented but not solved (`docs/TODO-host-isolation.md`)

## Testing
```bash
make test           # Unit tests
make test-e2e-short # E2E without Claude API calls
make test-e2e       # Full E2E with Claude API calls
make build          # Build ./cb binary
make images         # Build Docker images
```
