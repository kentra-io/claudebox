---
description: "Claudebox sandboxed Docker environment. Use when: installing system packages or runtimes (Java, Python, databases, native libs), encountering 'command not found' or missing dependency errors, Docker port binding or socket errors, or compose networking issues. System packages MUST go in .claudebox/Dockerfile, not installed at runtime."
---

# Claudebox Environment

You are running inside a **claudebox** container — a sandboxed Docker environment for Claude Code agents.

## Environment

- **OS**: Ubuntu 24.04, user `agent` (UID 501:20)
- **Project**: bind-mounted at the current working directory
- **Tools**: Node 22, Docker CLI + Compose, git, ripgrep, jq, build-essential, socat, tmux

## Docker Socket Proxy

All Docker commands go through a socket proxy. Direct access to the Docker socket is blocked.

- **DOCKER_HOST**: `tcp://claudebox-socket-proxy:2375`
- **Allowed**: container, image, network, volume, build, exec operations
- **Blocked**: raw socket access, privileged operations
- **Port binding**: All `-p`/`--publish` flags are silently stripped — you cannot expose ports to the host
- **Container name rewriting**: Container names are automatically prefixed with `COMPOSE_PROJECT_NAME` to prevent collisions across worktrees
- **Worktree visibility**: `docker ps` only shows containers belonging to the current worktree

### Port binding errors

If a service needs to be accessed, use Docker networking (container-to-container) instead of host port bindings. Containers on the same `claudebox` network can reach each other by name.

## Compose Bridge

The `dcompose-bridge` script connects this container to docker-compose networks with socat forwarding:

- **Connect**: `dcompose-bridge` (auto-runs when using `docker compose up` via the wrapper)
- **Disconnect**: `dcompose-bridge -d`
- Uses `CLAUDEBOX_CONTAINER_NAME` env var to identify this container

## Worktree Isolation

Each git worktree gets its own isolated container:

- **COMPOSE_PROJECT_NAME**: auto-set per worktree to namespace compose resources
- Containers in different worktrees cannot see each other via `docker ps`
- Each worktree has its own compose networks and volumes

## Key Environment Variables

| Variable | Purpose |
|---|---|
| `DOCKER_HOST` | Points to socket proxy (`tcp://claudebox-socket-proxy:2375`) |
| `COMPOSE_PROJECT_NAME` | Worktree-scoped compose namespace |
| `CLAUDEBOX_CONTAINER_NAME` | This container's name (used by dcompose-bridge) |
| `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` | Set to `1` — disables telemetry |

## Constraints

- **No host port publishing** — `-p` flags are dropped by the proxy
- **No raw Docker socket** — all access goes through the proxy
- **Capabilities**: `--cap-drop=ALL` with only `NET_RAW` added back
- **`/tmp`** is a size-limited tmpfs (default 2GB)
- **No privileged containers** — `--privileged` is blocked

## Session Capture

Claudebox records session transcripts to `.claude/sessions/` on task completion. This directory is `.gitignore`d and should not be committed. Sessions are stored as `.jsonl` files with a metadata header line followed by the raw Claude Code session transcript.

## Testcontainers

[Testcontainers](https://testcontainers.com/) requires port publishing, which claudebox strips by default. To enable it, the **host user** must add this to their `claudebox.yaml`:

```yaml
docker:
  testcontainers: true
```

Then rebuild: `cb rm && cb run`.

### What this enables

- Port publishing is allowed for this agent (via `claudebox.allow-port-publish=true` label)
- `TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal` — tells testcontainers to connect via the host bridge instead of `localhost`
- `TESTCONTAINERS_RYUK_DISABLED=true` — Ryuk cleanup sidecar is unnecessary (claudebox manages lifecycle) and can conflict with the socket proxy

### How to check if testcontainers is enabled

```bash
# These env vars are present when testcontainers mode is active:
echo $TESTCONTAINERS_HOST_OVERRIDE    # should be "host.docker.internal"
echo $TESTCONTAINERS_RYUK_DISABLED    # should be "true"
```

If these are not set, testcontainers will fail with port binding or connection errors. Ask the user to enable `docker.testcontainers: true` in their `claudebox.yaml` on the host.

### Supported languages

All testcontainers implementations work (Java, Node.js, Go, Python, .NET) — they all use the same Docker API and respect the same environment variables.

### Docker API version (Java)

Docker Engine 29+ requires API version >= 1.44, but docker-java (used by testcontainers 1.x) defaults to 1.32. Fix by creating `src/test/resources/docker-java.properties`:

```properties
api.version=1.44
```

### Limitations

- **No privileged containers** — blocked regardless of testcontainers config
- **No host network mode** — containers must use bridge networking
- **Port collisions** — parallel agents may conflict on fixed host ports; use random port allocation (testcontainers default)
- **Bind mounts** — must be within the project directory; prefer Docker volumes (testcontainers default)

## Installing System Packages

If you need OS-level packages (JDK, Python runtime, system libraries, native compilers, etc.), do **not** install them at runtime with `apt-get`. Instead, add them to the project's `.claudebox/Dockerfile`:

```Dockerfile
FROM claudebox-agent:latest

RUN apt-get update && apt-get install -y \
    openjdk-21-jdk \
    postgresql-client
```

Run `cb build` on the host to rebuild the image, then `cb rm && cb run` to start a fresh container.

**User-space tools** (pip packages, npm packages, cargo crates used as libraries) can be installed normally at runtime — no Dockerfile change needed.

## Continuous Learning

Claudebox includes a continuous learning system that captures tool-use patterns and generates project-specific "instincts" — learned behaviors with confidence scoring.

### How It Works

1. **PreToolUse/PostToolUse hooks** capture every tool call to `.claude/learning/observations.jsonl` (secrets scrubbed)
2. A **background observer** (Haiku-powered) periodically analyzes observations for recurring patterns
3. Detected patterns become **instincts** stored in `.claude/learning/instincts/personal/`
4. Instinct confidence scores (0.3–0.85) increase with repeated observations

### Storage

All data is project-scoped under `<git-root>/.claude/learning/`. This directory is gitignored.

- `observations.jsonl` — raw tool-use events
- `instincts/personal/` — learned instincts (markdown files with YAML frontmatter)
- `instincts/inherited/` — imported instincts from other projects
- `observer.log` — observer daemon log

### CLI Commands

```bash
# Check status
python3 .claude/skills/continuous-learning/scripts/instinct-cli.py status

# Learn from historical sessions
python3 .claude/skills/continuous-learning/scripts/instinct-cli.py retroactive

# Prune stale instincts
python3 .claude/skills/continuous-learning/scripts/instinct-cli.py prune
```

### Disabling

Set `continuous_learning: false` in `claudebox.yaml` or `.claudebox/config.yaml`:

```yaml
claude:
  continuous_learning: false
```

Then `cb rm && cb run` to recreate the container without the learning hooks.

## When to Use This Knowledge

- When you need to install system packages, runtimes, or native dependencies (Java, Python, Ruby, Go, databases, system libraries, etc.) — these MUST go in the `.claudebox/Dockerfile`, not installed at runtime
- When you detect you're inside a claudebox container (check for `CLAUDEBOX_CONTAINER_NAME` env var)
- When encountering "command not found" or missing runtime/compiler errors
- Docker errors related to port binding or socket access
- Compose networking or cross-container communication questions
- Questions about available tools or environment capabilities

## Host Environment

The host machine has these development tools installed. When adding system packages to `.claudebox/Dockerfile`, match these versions where possible.

- **Java**: openjdk version "24" 2025-03-18
- **Node.js**: v24.11.1
- **Python**: Python 3.14.3
- **Go**: go version go1.26.0 darwin/arm64
- **Rust**: rustc 1.93.1 (01f6ddf75 2026-02-11)
- **Ruby**: ruby 2.6.10p210 (2022-04-12 revision 67958) [universal.arm64e-darwin25]
