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
git clone https://github.com/kentra-io/claudebox.git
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

security:
  allow_nested_box_creation: false   # opt-in, see "Nested box creation" below
```

### Nested box creation

By default, the socket proxy refuses any request from inside an agent container that (a) sets `claudebox.*` labels or (b) bind-mounts a host path outside that container's own project directory — an agent cannot use the proxied Docker socket to run `cb run` itself and create a sibling box. Set `security.allow_nested_box_creation: true` to opt a project into a **non-escalating** relaxation. Non-escalating means precisely: a sibling can never gain **a different project's identity**, **a host path** the requester doesn't already have, or **the host-port-publish privilege** the requester itself lacks.

- `claudebox.project-path`, if a sibling sets it, must equal the requester's own project path — a box can never forge a *different* project's identity to escape its own boundary by proxy.
- `claudebox.allow-port-publish`: this label exempts a container from the proxy's port-binding stripping (`-droppublishports`), letting it bind **host** ports — a real host privilege. If a sibling sets it truthy, the requester's *own* container must already carry `claudebox.allow-port-publish=true`; otherwise the request is rejected. An unprivileged agent cannot mint a privileged sibling.
- A bind mount source outside the requester's project is allowed **only if** it's a subpath of one of the requester's *own* existing mounts (e.g. `~/.claude`, `~/.agents`, its project dir). A sibling can therefore only ever be handed a host path the requester already had — no new host path is ever exposed.
- The remaining labels (`claudebox.worktree`, `claudebox.compose-prefix`, `claudebox.managed`) are *not* pinned to the requester's values — a legitimate sibling for a different worktree of the same project necessarily has a different worktree and compose-prefix. They stay forgeable, but only *within the same project* (project-path is pinned), so this is a within-project isolation nuance, not a host escape or cross-project break.

This is a proxy-wide flag (the socket proxy is a single shared, **host-wide singleton** container): enabling it relaxes the check for **every** box that shares the proxy, and it only takes effect when the proxy is next (re)created. After enabling it, rebuild and recreate the proxy (`docker rm -f claudebox-socket-proxy`, then `cb run` from an opted-in project **using a freshly built `cb`** — see below). Note a later `cb run` from a *non*-opted-in project could recreate the proxy **without** the flag. Leave it `false` (the default) unless a project specifically needs an agent to spawn its own sibling boxes. (The proxy also honors an `SP_ALLOWNESTEDBOX` env var as the flag default — make sure it isn't stray-set to a truthy value in the environment where the proxy container is launched.)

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
- **Socket proxy isolation** — the agent container never sees the real Docker socket. The proxy filters API calls, strips port bindings, restricts bind mounts, and scopes visibility to the current worktree. An opt-in, non-escalating relaxation (`security.allow_nested_box_creation`) lets an agent create sibling boxes without ever gaining a host path, a port-publish privilege, or a project identity it didn't already have.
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
