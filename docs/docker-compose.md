# Docker Compose in Claudebox

## Overview

Docker Compose works out of the box in claudebox — no special configuration needed. The agent container has Docker CLI and Compose pre-installed, and the socket proxy + bridge scripts handle networking automatically.

## How it works

### Architecture

```
Agent Container ──tcp:2375──▶ Socket Proxy ──unix──▶ Docker Daemon
                                  │
                            ┌─────┴──────┐
                            │ Rewrites   │
                            │ container  │
                            │ names &    │
                            │ strips     │
                            │ ports      │
                            └────────────┘
```

### Key components

1. **Socket proxy** (`claudebox-socket-proxy`): Sits between the agent and Docker daemon. Rewrites container names with `COMPOSE_PROJECT_NAME` prefix to prevent collisions between parallel agents, and strips host port bindings.

2. **`dcompose-bridge`**: Connects the agent container to compose service networks so it can reach services directly by hostname (e.g., `postgres:5432`).

3. **`docker-compose-wrapper`**: Intercepts `docker compose up` to automatically run `dcompose-bridge` after services start.

4. **`COMPOSE_PROJECT_NAME`**: Set automatically to the agent's compose prefix, ensuring each agent's compose services are namespaced.

### Container name rewriting

The proxy rewrites container names in Docker API requests using the `COMPOSE_PROJECT_NAME` prefix. This means:

- `docker compose up` creates containers like `claudebox-abc123-postgres-1` instead of `project-postgres-1`
- Each parallel agent gets its own isolated set of compose services
- `docker compose down` only removes that agent's containers

### Port bindings

Host port bindings are stripped by default. Compose services communicate over the Docker bridge network, so published ports aren't needed — the agent connects directly via service hostnames after `dcompose-bridge` runs.

## Usage

Inside a claudebox session, just use compose normally:

```bash
docker compose up -d
# Services are reachable by hostname: postgres, redis, etc.

docker compose down
```

### Custom compose files

```bash
docker compose -f docker-compose.yml -f docker-compose.test.yml up -d
```

### Profiles

```bash
docker compose --profile testing up -d
```

### Cleanup

Compose services are cleaned up when you run `docker compose down` or `cb destroy`. The `dcompose-bridge` cleanup runs automatically:

```bash
dcompose-bridge -d  # Disconnect from compose networks
```

## Limitations

- **No host network mode**: Compose services must use bridge networking (default)
- **No host port publishing**: Port bindings are stripped; services talk over bridge networks. If you need published ports (e.g., for testcontainers), see [testcontainers.md](testcontainers.md)
- **Bind mounts**: Mount sources must be within the project directory. The proxy blocks mounts outside the project path.
- **Single compose file per agent**: While you can use multiple `-f` flags, all services share the same `COMPOSE_PROJECT_NAME` namespace
