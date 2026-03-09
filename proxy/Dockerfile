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

FROM golang:1-alpine AS build
RUN apk add --no-cache git
WORKDIR /src

# Clone upstream at latest main — pin to a tag/commit for reproducible builds
RUN git clone --depth 1 https://github.com/wollomatic/socket-proxy.git .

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
