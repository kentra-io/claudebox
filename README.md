# Claudebox

Run [Claude Code](https://docs.anthropic.com/en/docs/claude-code) in sandboxed Docker containers. Single static Go binary, no runtime dependencies beyond Docker.

Claudebox creates isolated containers per project (and per git worktree), with a filtered Docker socket proxy that prevents the agent from escaping the sandbox.

## Prerequisites

- **Go 1.22+**
- **Docker Desktop** (or Docker Engine on Linux)
- **Claude Code** auth — run `claude auth login` on the host first

## Installation

```bash
# Clone the repo
git clone https://github.com/swarmhq/claudebox.git
cd claudebox

# Build and install to $GOPATH/bin
make install

# Build the Docker images (proxy + agent)
make images
```

Make sure `$GOPATH/bin` (usually `~/go/bin`) is in your `PATH`:

```bash
# Add to ~/.zshrc or ~/.bashrc
export PATH="$HOME/go/bin:$PATH"
alias cb=claudebox
```

Verify:

```bash
cb --version
```

## Quick Start

```bash
cd your-project/

# Launch a sandboxed Claude session (builds infra on first run)
cb run

# Open a shell in the running container
cb shell

# Resume a previous Claude session
cb attach

# Run a command in a running box non-interactively (for scripts/automation)
cb exec mybox claude -p "..." --output-format stream-json

# List all claudebox containers
cb list

# Destroy the container for the current project
cb destroy
```

## Configuration

Drop a `claudebox.yaml` in your project root to customize:

```yaml
image: claudebox-agent:latest

resources:
  cpus: 2
  memory: 8g
  tmpfs_size: 2g

network:
  expose_host_ports: []    # e.g. [3001, 5432]

env:
  NODE_ENV: development

claude:
  model: opus
  max_turns: 50
  system_prompt: ""
  idle_notification: true
```

## Commands

| Command | Alias | Description |
|---|---|---|
| `cb run` | *(default)* | Create container (if needed) and start a Claude session |
| `cb shell` | | Interactive bash in the container |
| `cb attach` | | Resume a Claude session (`claude --resume`) |
| `cb exec [--workdir <path>] [-e KEY=VAL ...] <box> <command> [args...]` | | Run a command in a running box non-interactively, streaming stdio through and propagating the exit code |
| `cb list` | `cb ls` | List all claudebox containers |
| `cb destroy [name]` | `cb rm` | Remove a container (default: current project) |
| `cb build` | | Build proxy + agent Docker images |
| `cb init` | | Initialize project (`.claudebox/config.yaml` + skill symlink) |
| `cb login` | | Re-provision credentials into the running container |
| `cb worktree create <branch>` | `cb wt` | Create a git worktree with its own container |
| `cb completion [shell]` | | Print shell completion script (bash, zsh, fish) |

## Architecture

```
Host
 ├── cb CLI (Go binary)
 │     Orchestrates container lifecycle, config loading, credential provisioning
 │
 ├── Socket Proxy Container (claudebox-socket-proxy)
 │     Filtered Docker socket — allows container/network ops,
 │     blocks privileged/host-access APIs, rewrites container names,
 │     enforces worktree-scoped visibility
 │
 └── Agent Container (claudebox-agent)
       Ubuntu 24.04 + Node 22 + Docker CLI + Claude Code
       Bind-mounts project dir, talks to Docker through the proxy
       One container per project+worktree (deterministic naming)
```

### Key design decisions

- **Commander interface** — all Docker/OS commands go through an abstract `Commander` interface, making the entire CLI unit-testable with a `MockCommander`.
- **Deterministic container names** — `claudebox-<sha256(projectPath:worktree)[:12]>` ensures one container per project per worktree.
- **Socket proxy isolation** — the agent container never sees the real Docker socket. The proxy filters API calls, strips port bindings, restricts bind mounts, and scopes visibility to the current worktree.
- **Zero runtime deps** — single static binary. Only needs Docker on the host.

### Directory layout

```
main.go                    Entry point and command dispatch
internal/
  config/                  YAML config loading with defaults
  docker/
    client.go              Commander interface + MockCommander
    container.go           Container lifecycle (create, destroy, list)
    proxy.go               Socket proxy management
    network.go             Docker network setup
    image.go               Image build/pull
    credentials.go         ~/.claude + keychain credential provisioning
  naming/                  Deterministic container naming
  cmd/                     Command implementations (run, shell, attach, etc.)
proxy/                     Socket proxy (Go, separate module, built in Docker)
container/                 Agent Dockerfile + bridge scripts
test/e2e/                  End-to-end tests
```

## Development

```bash
make build          # Build ./cb binary
make test           # Unit tests
make test-e2e-short # E2E without Claude API calls
make test-e2e       # Full E2E (requires Docker + Claude auth)
make images         # Build Docker images
make clean          # Remove build artifacts
```

## License

MIT
