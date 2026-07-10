# Claudebox socket-proxy fork
#
# Based on wollomatic/socket-proxy with expanded HostConfig blocking.
# The upstream proxy filters Docker API requests by method+path regex and
# blocks unauthorized bind mounts. This fork adds -blockunsafe to also
# reject container create/update requests with dangerous HostConfig fields
# (Privileged, CapAdd, host namespaces, SecurityOpt, Devices, etc.).
#
# Build:  docker build -t claudebox-socket-proxy:latest claudebox/proxy/
# Test:   docker run --rm claudebox-socket-proxy:latest -help

# Pinned by digest for reproducible, tamper-evident builds. golang:1.26-alpine
# (go1.26.5) — the toolchain patch that fixes GO-2026-5856 (crypto/tls). Bump the
# tag+digest together; Dependabot (docker ecosystem) tracks this.
FROM golang:1.26-alpine@sha256:0178a641fbb4858c5f1b48e34bdaabe0350a330a1b1149aabd498d0699ff5fb2 AS build
RUN apk add --no-cache git
WORKDIR /src

# Clone upstream at a PINNED commit for reproducible builds and to prevent a
# silently-changed (or compromised) upstream from altering the security-critical
# proxy. Bump deliberately after reviewing the upstream diff.
#
# This commit is intentionally the current tip of upstream `main`, which is
# AHEAD of the latest tagged release (v1.12.2 = 08dca43). We track the tip
# because the fork's overlaid patches (visibility.go, bindmounts.go, …) are
# developed against it; move it back to a release commit only if provenance
# ever matters more than currency, and review the diff either way.
ARG SOCKET_PROXY_COMMIT=a23384d2cf4a89f5f6ce4d070a3f5c46545b67a0
RUN git init -q && git remote add origin https://github.com/wollomatic/socket-proxy.git && \
    git fetch -q --depth 1 origin "${SOCKET_PROXY_COMMIT}" && git checkout -q FETCH_HEAD

# Overlay Claudebox additions: unsafe HostConfig blocking, bind mount enforcement,
# port binding stripping, container name rewriting, worktree visibility, and modified request handler
COPY hostconfig.go cmd/socket-proxy/hostconfig.go
COPY bindmounts.go cmd/socket-proxy/bindmounts.go
COPY portbindings.go cmd/socket-proxy/portbindings.go
COPY containernames.go cmd/socket-proxy/containernames.go
COPY visibility.go cmd/socket-proxy/visibility.go
COPY handlehttprequest.go cmd/socket-proxy/handlehttprequest.go

# Build all binaries (socket-proxy + healthcheck)
RUN CGO_ENABLED=0 go build -tags=netgo -ldflags="-w -s -X 'main.version=claudebox'" -trimpath -o / ./...

FROM scratch
LABEL org.opencontainers.image.source=https://github.com/wollomatic/socket-proxy \
      org.opencontainers.image.description="Claudebox socket proxy — wollomatic/socket-proxy fork with unsafe HostConfig blocking and worktree isolation" \
      org.opencontainers.image.licenses=MIT
# Run as root to access /var/run/docker.sock (owned by root in Docker Desktop's VM).
# The scratch image contains only static binaries — minimal attack surface.
VOLUME /var/run/docker.sock
EXPOSE 2375
ENTRYPOINT ["/socket-proxy"]
COPY --from=build /healthcheck /socket-proxy /
