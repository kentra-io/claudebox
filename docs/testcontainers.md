# Testcontainers in Claudebox

## Overview

[Testcontainers](https://testcontainers.com/) is a library for spinning up throwaway Docker containers for integration tests (databases, message brokers, etc.). It relies on publishing container ports to the host and connecting via `getMappedPort()`.

By default, claudebox's socket proxy strips all port bindings from Docker API requests to prevent host port collisions between parallel agents. This breaks testcontainers. The `docker.testcontainers` config flag opts your project into port publishing and injects the environment variables testcontainers needs.

## Configuration

Add to your `claudebox.yaml`:

```yaml
docker:
  testcontainers: true
```

That's it. No other changes needed.

## What happens under the hood

When `docker.testcontainers: true` is set:

1. **Label**: The agent container gets `claudebox.allow-port-publish=true`. The socket proxy checks this label on each container create/update request — if present, it skips port binding stripping for that agent's requests.

2. **Environment variables**:
   - `TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal` — The agent runs inside a container, so `localhost` doesn't reach the Docker host. This tells testcontainers to connect via the host bridge instead.
   - `TESTCONTAINERS_RYUK_DISABLED=true` — Ryuk is testcontainers' cleanup sidecar. Claudebox manages container lifecycle via `cb destroy`, so Ryuk is unnecessary and can cause permission issues with the socket proxy.

3. **Host entry**: `--add-host=host.docker.internal:host-gateway` ensures DNS resolution works on Linux. Docker Desktop provides this automatically, but the flag is harmless there.

## Supported languages

The mechanism is language-agnostic. All testcontainers implementations use the same Docker API and respect the same environment variables:

- **Java** (`org.testcontainers:testcontainers`)
- **Node.js** (`testcontainers`)
- **Go** (`github.com/testcontainers/testcontainers-go`)
- **Python** (`testcontainers`)
- **.NET** (`Testcontainers`)

## Limitations

- **No privileged containers**: The proxy blocks privileged mode regardless of testcontainers config
- **No host network mode**: Containers must use bridge networking
- **Port collisions**: With port publishing enabled, parallel agents running the same testcontainers suite may hit port conflicts if tests bind to fixed host ports. Use random port allocation (testcontainers default) to avoid this.
- **Bind mounts**: Testcontainers temp files must be within the project directory (proxy enforces bind mount restrictions). Most testcontainers implementations use Docker volumes by default, which are unaffected.
