#!/usr/bin/env bash
set -euo pipefail

# Build Claudebox Docker images (proxy + agent container)

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLAUDEBOX_DIR="$(dirname "$SCRIPT_DIR")"

echo "=== Building Claudebox Socket Proxy ==="
docker build -t claudebox-socket-proxy:latest "$CLAUDEBOX_DIR/proxy/"

echo ""
echo "=== Building Claudebox Agent Container ==="
docker build -t claudebox-agent:latest "$CLAUDEBOX_DIR/container/"

echo ""
echo "=== Done ==="
echo "Images built:"
docker images --format "  {{.Repository}}:{{.Tag}}  {{.Size}}" | grep claudebox || true
