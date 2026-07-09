# Security

## Threat model and boundary

Claudebox runs Claude Code inside a Docker container whose only path to the
Docker daemon is a **hardened socket proxy** (`proxy/`). That proxy is the
**entire** security boundary. It filters the Docker API by method/path, enforces
per-project bind-mount rules, blocks dangerous `HostConfig` fields, strips host
port bindings, and isolates containers by project + worktree. Each box also runs
with `--cap-drop=ALL` (plus `NET_RAW`), `--security-opt=no-new-privileges`, and a
read-only Docker socket mount.

This model is designed to contain **accidental** damage and **casual**
misbehavior from an agent working on your own code. It is **not** a hard
isolation boundary for hostile, multi-tenant workloads: all boxes share the host
kernel and a single Docker daemon, mediated only by the proxy. A VM / microVM
based isolation model is planned to replace this approach; the limitations below
are **accepted** under the current design.

A pre-release audit found and fixed several socket-proxy escapes (fail-open body
parsing, an unversioned-API-path bypass, `--mount` / bind-backed-volume /
`VolumesFrom` bind bypasses, privileged `exec`, and a cross-project visibility
leak). The items below are the **known, currently-open** limitations.

## Known limitations

Severity reflects impact **and** exploit difficulty under the intended usage
(an agent operating on your own code). "Situational" means severity depends on
how you deploy (e.g. running untrusted code, or a heterogeneous fleet).

### 1. Cross-box identity spoofing — HIGH (situational)
The proxy identifies the requesting box by the **source IP** of its connection.
All boxes share one Docker bridge and keep `NET_RAW`, so a box running malicious
code can ARP-spoof a peer's IP and act **as that peer** at the proxy.
- **Impact:** defeats project/worktree isolation for the impersonated peer —
  read its mounted source and `env:`-injected secrets, and steal the Claude
  OAuth token present in every box (via `docker exec` into the peer's
  container). Additionally gains host-port-publish or nested-box creation *if*
  the impersonated box has those. **Not** a host or container escape.
- **Requires:** actively malicious, competent code in a box (ARP poisoning +
  TCP session hijack on the shared bridge) — not casual agent misbehavior.
- **Mitigation options (not applied):** drop `NET_RAW` (cheap; closes it and the
  ARP-DoS below — preserve `ping` via the `net.ipv4.ping_group_range` sysctl),
  per-box networks, or per-box mTLS identity at the proxy.

### 2. Label-less "system" container carve-out — MEDIUM
The visibility filter treats any container without `claudebox.*` labels as a
shared "system" container so a box can manage its own `docker compose` apps.
But **every** project's compose app containers are label-less.
- **Impact:** a box can `docker exec` / `docker cp` / `docker rm` other
  projects' running app containers (read their data/secrets, or disrupt them).
  The claudebox boxes themselves are label-protected, so this reaches app
  containers, not peer boxes' credentials.
- **Fix direction:** attribute compose containers to the owning box via
  `com.docker.compose.project` == the requester's `COMPOSE_PROJECT_NAME`.

### 3. Un-gated destructive / build endpoints — MEDIUM / LOW
Some endpoints are not ownership-checked:
- `DELETE /images/{}`, `DELETE /networks/{}`, `DELETE /volumes/{}` — a box can
  remove images/networks/volumes another project depends on (cross-project DoS,
  or data loss when deleting a volume holding another project's data).
- `POST /build` — build `RUN` steps can request the host network namespace
  (`--network=host`), reaching host-local services, and can consume unbounded
  disk/CPU.
- **Fix direction:** gate DELETE by resource ownership; block or network-isolate
  builds.

### 4. Host gateway reachability — LOW
Containers on a bridge network can reach the host gateway IP directly.
`--add-host` is not set by default (no name resolution), but IP-level access
remains. See [`todo/host-isolation.md`](todo/host-isolation.md) for detail and
why true port isolation is OS-dependent and out of scope for the current design.

### 5. No PID limit (fork-bomb DoS) — LOW
Boxes have CPU and memory limits but no `--pids-limit`. A fork bomb can exhaust
the host PID table and starve sibling boxes / the daemon before memory limits
bite. **Fix direction:** add `--pids-limit` in `internal/docker/container.go`.

### 6. Host-wide nested-box relaxation — LOW (operational)
`security.allow_nested_box_creation` relaxes the **shared, host-wide** socket
proxy for **every** box once any project's `cb run` recreates the proxy with the
flag (the relaxation is non-escalating — see `CLAUDE.md` — but it is not
scoped to the opting-in project). Enable it deliberately.

### 7. `readonly_paths` with a literal colon — LOW
A configured read-only path containing `:` could be mis-split when constructing
the `src:dst:ro` bind. Only the config author (a trusted party) can trigger it.
**Fix direction:** validate/escape paths.

### 8. `proxy/containernames.go` has no tests — LOW (process)
The container-name rewriting logic (prevents collisions between parallel agents)
is the one proxy file without unit tests. A bug there could let one box act on
another's container. **Fix direction:** add table-driven tests as the sibling
proxy files have.

## Reporting a vulnerability

Please report security issues privately via GitHub's **"Report a vulnerability"**
(Security → Advisories) rather than a public issue, so a fix can be prepared
before disclosure.
