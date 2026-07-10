# Claudebox — Persistent container image for running Claude Code agents
# Ubuntu 24.04 with Node 22, Docker CLI + Compose, Claude Code CLI, and dev tools

# Pinned by digest for reproducible, tamper-evident builds. Bump the tag+digest
# together; Dependabot (docker ecosystem) tracks this.
FROM ubuntu:26.04@sha256:b7f48194d4d8b763a478a621cdc81c27be222ba2206ca3ca6bc42b49685f3d9e

ENV DEBIAN_FRONTEND=noninteractive
ENV LANG=C.UTF-8
ENV LC_ALL=C.UTF-8
ENV PATH="/home/agent/.local/bin:${PATH}"

# System packages
RUN apt-get update && apt-get install -y --no-install-recommends \
    git curl python3 ripgrep jq build-essential ca-certificates gnupg tmux socat \
  && rm -rf /var/lib/apt/lists/*

# Chromium/Playwright system dependencies (headless browser support)
RUN apt-get update && apt-get install -y --no-install-recommends \
    libglib2.0-0t64 libnss3 libnspr4 libatk1.0-0t64 libdbus-1-3 \
    libatspi2.0-0t64 libx11-6 libxcomposite1 libxdamage1 libxext6 \
    libxfixes3 libxrandr2 libgbm1 libxcb1 libxkbcommon0 libasound2t64 \
  && rm -rf /var/lib/apt/lists/*

# Node.js 22 via NodeSource
RUN curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
  && apt-get install -y nodejs \
  && rm -rf /var/lib/apt/lists/*

# Docker CLI + Compose plugin (client only, no daemon)
RUN install -m 0755 -d /etc/apt/keyrings \
  && curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc \
  && chmod a+r /etc/apt/keyrings/docker.asc \
  && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] \
     https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo "$VERSION_CODENAME") stable" \
     > /etc/apt/sources.list.d/docker.list \
  && apt-get update \
  && apt-get install -y --no-install-recommends docker-ce-cli docker-compose-plugin \
  && rm -rf /var/lib/apt/lists/*

# Docker Compose bridge helper (connects agent to compose networks + socat forwarding)
COPY dcompose-bridge /usr/local/bin/dcompose-bridge
RUN chmod +x /usr/local/bin/dcompose-bridge

# Docker wrapper — intercepts `docker compose up` and auto-runs dcompose-bridge
COPY docker-compose-wrapper /usr/local/bin/docker
RUN chmod +x /usr/local/bin/docker

# Create agent user with UID 501 (matches macOS default user)
# GID 20 = staff on macOS; use dialout as fallback on Linux
RUN groupadd -g 20 agentgroup 2>/dev/null || true \
  && useradd -m -u 501 -g 20 -s /bin/bash agent 2>/dev/null \
  || useradd -m -u 501 -s /bin/bash agent

# Ensure agent home dirs exist for Claude runtime state
# Note: .claude/ is NOT created here — it's provisioned via docker cp at runtime
# to avoid double-nesting issues
RUN mkdir -p /home/agent/.local/bin /home/agent/workspace \
  && chown -R 501:20 /home/agent

USER agent
WORKDIR /home/agent

# Claude Code CLI — installed AS the agent user so the native install lands at
# /home/agent/.local/bin/claude with its /home/agent/.local/share/claude support
# directory. Claude Code >=2.1.195 runs a startup self-check on this canonical
# location; a root-owned copy elsewhere triggers a "missing or broken" warning
# and breaks the in-place auto-updater. /home/agent/.local/bin is already first
# on PATH (see ENV above), so this binary is what `docker exec ... claude` runs.
# CLAUDE_CACHEBUST is set to a fresh value on every build so this layer is never
# cached — ensuring we always pull the latest Claude Code release.
ARG CLAUDE_CACHEBUST=unset
RUN echo "claude cachebust: ${CLAUDE_CACHEBUST}" \
  && curl -fsSL https://claude.ai/install.sh | bash

ENTRYPOINT ["tail"]
CMD ["-f", "/dev/null"]
