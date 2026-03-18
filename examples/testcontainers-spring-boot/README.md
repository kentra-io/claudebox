# Testcontainers + Spring Boot Example

Demonstrates running testcontainers-based integration tests inside claudebox.

## What this does

A minimal Spring Boot 3 app with PostgreSQL integration tests using testcontainers.
The test spins up a PostgreSQL container, runs a simple query, and verifies connectivity.

## Setup

```yaml
# claudebox.yaml
docker:
  testcontainers: true
```

This single flag enables port publishing and configures the testcontainers environment.

### Docker API version

Docker Engine 29+ requires API version >= 1.44, but docker-java (used by testcontainers 1.x)
defaults to 1.32. The `src/test/resources/docker-java.properties` file pins `api.version=1.44`
to fix this. This applies both on the host and inside claudebox.

## Running

### On the host

```bash
cd examples/testcontainers-spring-boot
./mvnw test
```

### Inside claudebox

```bash
cd examples/testcontainers-spring-boot
cb run
# Inside the agent (install JDK first if needed):
cd examples/testcontainers-spring-boot
./mvnw test
```

## How it works

1. `docker.testcontainers: true` adds the `claudebox.allow-port-publish=true` label
2. The socket proxy skips port binding stripping for this agent
3. `TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal` routes connections through the host bridge
4. `TESTCONTAINERS_RYUK_DISABLED=true` prevents Ryuk cleanup conflicts
