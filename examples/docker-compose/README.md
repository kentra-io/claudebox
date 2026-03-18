# Docker Compose Example

Demonstrates running a multi-service app with Docker Compose inside claudebox.

## What this does

A minimal Node.js app that connects to PostgreSQL and Redis via Docker Compose.
No special claudebox configuration is needed — compose works out of the box.

## Running

```bash
cb run
# Inside the agent:
cd examples/docker-compose
docker compose up -d
node app/index.js
docker compose down
```

## How it works

1. `docker compose up` starts PostgreSQL and Redis containers
2. The `dcompose-bridge` script automatically connects the agent to compose networks
3. Services are reachable by hostname (`postgres`, `redis`) — no port publishing needed
4. Container names are prefixed with the agent's `COMPOSE_PROJECT_NAME` to prevent collisions
