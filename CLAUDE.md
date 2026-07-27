# CLAUDE.md

Standalone CLI (`cb`/`claudebox`) + Docker socket proxy + base container image for running Claude Code in sandboxed Docker containers. Written in Go — single static binary, no runtime dependencies.

## Commands

```bash
make build          # Build ./cb binary
make test           # Unit tests (go test ./...)
make images         # Build Docker images (runs ./cb build)
make install        # Install to GOPATH/bin + ~/.claude/skills/claudebox/
make clean          # Remove cb binary, .tmp/, test artifacts

# Run a single test
go test -run TestName ./internal/...

# E2E tests
make test-e2e-short # Without Claude API calls (requires Docker)
make test-e2e       # Full (requires Docker + Claude auth)
```

## Testing Rules

1. **Run `make test` after changing any `.go` file.** No exceptions. If tests fail, fix the implementation — NEVER modify existing tests to make them pass.
2. Every new behavior MUST have a test. Every bug fix MUST have a regression test.
3. Tests verify **observable behavior** (return values, errors, side effects), not implementation details. A test that breaks when you refactor without changing behavior is a bad test.
4. Mock ONLY at the `Commander` interface (the Docker/OS boundary). Do not mock internal functions.
5. Use `MockMatcher` for concurrent calls (e.g., `RunCommand` infra setup) and sequential `Results` for deterministic call chains. Prefer matchers over positional indexing when call order is non-deterministic. When a function mixes concurrent and sequential phases, use matchers for the concurrent calls and sequential `Results` for the deterministic remainder — see `newRunCommandMock()` in `run_test.go`.
6. Use table-driven tests for multiple cases of the same function.
7. Write one test, make it pass, then write the next. Do NOT write all tests first.
8. Pass the variadic `getenv` parameter through commands that call `termEnvArgs` (`RunCommand`, `ShellCommand`, `AttachCommand`). In tests, pass an explicit lookup function instead of using `os.Setenv`/`init()` hacks. The parameter defaults to `os.Getenv` in production.
9. Commands that write to stdout should accept an optional `io.Writer` parameter (variadic, defaults to `os.Stdout`) so tests can capture output via `bytes.Buffer` instead of manipulating `os.Stdout` with pipes.

### Error Handling Policy
- **Required provisioners**: return wrapped errors. Never silently return nil on failure.
- **Optional provisioners**: print warning to stderr, return nil.
- **Infra setup** (mkdir, temp files): log warning to stderr, don't block.
- Never use bare `_ =` without a comment explaining why the error is safe to ignore.

### Shell Safety
- Never interpolate variables into `sh -c` strings. Use positional args (`$1`, `$2`) or `Commander.Run` with discrete arguments.
- Never interpolate user-controlled values into `sed`/`awk` patterns. Escape or use Go-side string replacement.

### Definition of Done
- [ ] `make test` passes
- [ ] `make build` succeeds
- [ ] New/changed behavior has tests

## Architecture

Three independent build targets with separate `go.mod` files:
- **Root** (`kentra.io/claudebox`): the `cb` CLI binary, single dep `gopkg.in/yaml.v3`
- **`proxy/`** (`claudebox-proxy-patches`): fork of wollomatic/socket-proxy, compiled inside Docker (not locally)
- **`test/e2e/`** (`claudebox/e2e`): E2E test suite

### CLI dispatch flow

`main.go` parses args → dispatches to `internal/cmd/*.go` → all Docker/OS calls go through `docker.Commander` interface → `RealCommander` (production) or `MockCommander` (tests).

### Commands

| Command | File | What it does |
|---|---|---|
| `cb run` (default) | `cmd/run.go` | Ensure infra → create/reuse container → start claude session |
| `cb shell` | `cmd/shell.go` | Interactive bash in container |
| `cb attach` | `cmd/attach.go` | `claude --resume` in container |
| `cb list` / `cb ls` | `cmd/list.go` | List managed containers |
| `cb destroy [name]` / `cb rm` | `cmd/destroy.go` | Remove container |
| `cb build` | `cmd/build.go` | Build proxy + agent images (or project image if `.claudebox/Dockerfile` exists) |
| `cb init` | `cmd/init.go` | Initialize project (.claudebox/config.yaml + skill symlink) |
| `cb login` | `cmd/login.go` | Re-provision credentials (falls back to `claude auth login`) |
| `cb worktree` / `cb wt` | `cmd/worktree.go` | Git worktree helper (create, ls, merge, rm, prune) |
| `cb completion` | `cmd/completion.go` | Shell completions (bash, zsh, fish) + shell wrapper for chdir |

### `cb run` orchestration (`internal/cmd/run.go`)

1. Auto-selects project image if `.claudebox/Dockerfile` exists
2. `EnsureImage` + `EnsureNetwork` run in parallel goroutines; `IsRunning` check runs concurrently
3. `EnsureSocketProxy` runs after network is ready (proxy joins the network)
4. `CreateContainer` if not already running → provision via `ContextBundle`:
   - **`claude_dir_source` mode** (per-agent, precedence): `ClaudeDirSourceProvisioner` (copy the materialized `.claude`) → `FileCredentialsProvisioner` (inject `.credentials.json`); no host `~/.claude` bound/copied. See the `claude_dir_source` subsection below.
   - **Legacy mode** (default): `CopyClaudeDir` (copies `~/.claude` wholesale) → `ProvisionKeychainCredentials`
   - **Non-legacy mode**: `ProvisionKeychainCredentials` → element provisioners (MCP servers, git identity)
   - Optionally `InjectIdleNotificationHook` (terminal bell on task completion) — skipped in bind-mount and `claude_dir_source` modes
5. `docker exec -it <name> claude --dangerously-skip-permissions` with optional `--model`, `--max-turns`, `--system-prompt`

### Commander interface (`internal/docker/client.go`)

```go
type Commander interface {
    Run(name string, args ...string) (stdout, stderr string, exitCode int, err error)
    RunWithInput(name string, input string, args ...string) (stdout, stderr string, exitCode int, err error)
    RunPassthrough(name string, args ...string) error
    RunInteractive(name string, args ...string) int
}
```

All external commands go through `Commander`. Non-zero exit codes are **not** errors — `Run` returns `(stdout, stderr, exitCode, err)` where `err` is only set on exec failure. `RealCommander` shells out via `os/exec`. `MockCommander` records calls for unit tests.

**MockCommander** supports two result modes (both can be used together):
- **Matchers** (`[]MockMatcher`): first-match-wins by command `Name` and `ArgPat` (substring on joined args). Use for concurrent calls or when positional ordering is fragile. `Times` limits matches (0 = unlimited).
- **Sequential** (`[]MockResult`): consumed in order by index. Used as fallback when no matcher matches.

Matchers are tried first; unmatched calls fall through to sequential Results.

### Provisioner interface (`internal/docker/provisioner.go`)

```go
type Provisioner interface {
    Provision(containerName string) error
}
```

`ContextBundle` sequences provisioners: `Add` (required, aborts on error) / `AddOptional` (warns on error, continues). Available provisioners: `ClaudeDirProvisioner`, `ClaudeDirSourceProvisioner` (copies a `claude_dir_source` dir), `CredentialsProvisioner` (macOS keychain), `FileCredentialsProvisioner` (`.credentials.json` file → container), `MCPProvisioner`, `GitIdentityProvisioner`.

### Credentials & provisioning (`internal/docker/credentials.go`)

- `CopyClaudeDir`: copies host `~/.claude` into container via tar, resolves symlinks, rewrites host home paths in `settings.json` to `/home/agent`
- `CopyClaudeDirFrom`: copies a **caller-materialized** `.claude` dir (`claude_dir_source`) into the container as `/home/agent/.claude` — no host read, no settings.json rewrite (the source is authored for the container). Backs `ClaudeDirSourceProvisioner`.
- `ProvisionKeychainCredentials`: **macOS-only**, uses `security find-generic-password` to extract from Keychain. Validates JSON structure (must have `claudeAiOauth.accessToken`), pipes into container via `docker exec -i`
- `ProvisionFileCredentials`: reads a host `.credentials.json` **file** (not the keychain) and injects it — the Linux/in-box path for the `claude_dir_source` mode. Shares `validateOAuthCredentials` / `writeCredentialsToContainer` with the keychain path. Backs `FileCredentialsProvisioner`.
- `InspectMounts`: `docker inspect -f {{json .Mounts}}` → the box's own bind mounts; used in-box to locate the host `.credentials.json` source.
- `MCPProvisioner`: selectively copies project-specific MCP server config from host `~/.claude.json`
- `GitIdentityProvisioner`: copies host git `user.name` and `user.email` into container
- `InjectIdleNotificationHook`: installs Claude Code Stop hook that writes terminal bell (`\a`) on task completion

### Socket proxy (`proxy/` → `claudebox-socket-proxy:latest`)

6 Go files + Dockerfile, fork of wollomatic/socket-proxy. Has its own `go.mod` to exclude from parent module (files are copied into Docker build, not compiled locally).

Custom flags beyond the upstream fork:
- `-blockunsafe`: rejects dangerous HostConfig fields on container create/update (Privileged, CapAdd, host PID/network/IPC modes, etc.) **and rejects a privileged exec** (`POST /containers/{id}/exec` with `Privileged:true`, which would otherwise regain the full capability set on a `--cap-drop=ALL` box). Under `-allownestedbox`, `CapAdd`/`SecurityOpt` on create are relaxed to a requester-subset check (see "Nested box creation"); all other unsafe fields — and privileged exec — stay hard-blocked. Create/update/exec bodies that fail to parse are rejected (fail-closed), and `CapAdd` is decoded with a daemon-faithful string-or-array type.
- `-rewritecontainernames`: rewrites container names in requests so agents use their `COMPOSE_PROJECT_NAME` prefix (caches per IP, 10s TTL)
- `-worktreevisibility`: filters `docker ps` responses (and gates container-targeted ops) so a box sees only containers in its own **project-path AND worktree**, plus label-less "system" containers. Scoping on project-path (not worktree alone) prevents cross-project leakage: two unrelated projects both run from their git root share `claudebox.worktree=main`, so a worktree-only check would make them mutually visible/exec-able on the shared proxy (`containerVisibleToRequester` in `visibility.go`).
- `-droppublishports`: strips port bindings from `docker run` requests (exception: `claudebox.allow-port-publish=true` label)
- `-allownestedbox`: opt-in, non-escalating relaxation of `checkBindMounts` so an already-running managed container can create sibling boxes — see "Nested box creation" below. Default off; passed by `EnsureSocketProxy` (`internal/docker/proxy.go`) only when the (re)creating project's config has `security.allow_nested_box_creation: true`.

Proxy source files:
- **bindmounts.go**: validates bind mount sources (`HostConfig.Binds` + `HostConfig.Mounts` structured `--mount` binds) against requesting container's `claudebox.project-path`; also implements the `-allownestedbox` relaxation (`decideNestedBindMounts`, `lookupRequesterInfo`, `lookupRequesterHostConfig`, `inspectContainer`). `rejectDangerousMounts` additionally blocks two host escapes that skip `collectBindSources`: an **inline bind-backed volume** (a `Type:"volume"` mount whose `VolumeOptions.DriverConfig.Options` bind-backs to a host path) and **`HostConfig.VolumesFrom`** (inherits another container's mounts — e.g. the proxy's own Docker socket → unproxied daemon access). `checkVolumeCreate` blocks the same bind-backed volume via the standalone `POST /volumes/create` endpoint. All three are rejected regardless of `-allownestedbox`.
- **hostconfig.go**: blocks dangerous HostConfig fields (`decideUnsafeStrict`); under `-allownestedbox`, relaxes `CapAdd`/`SecurityOpt` to a requester-subset check (`decideNestedHostConfig`)
- **portbindings.go**: strips host port bindings (blocking on unparseable bodies)
- **containernames.go**: prefixes names with requester's compose prefix
- **visibility.go**: project- and worktree-scoped isolation (`containerVisibleToRequester`)
- **handlehttprequest.go**: pipeline orchestration

**Container-path matching**: the three create/update checkers (`checkBindMounts`, `checkUnsafeRestrictions`, `stripPortBindings`) classify the request path via `classifyContainerRequest`, which treats the `/vX.Y/` API-version prefix as **optional**. The daemon serves unversioned paths (e.g. `POST /containers/create`) and the allowlist regex permits them, so anchoring a check on a fixed version-prefixed index would let an unversioned request bypass it. All three also **fail closed** (403) on a create/update body they cannot parse, and `hostconfig.go` decodes `CapAdd` with a daemon-faithful string-or-array type (`strSlice`) so a bare-string `CapAdd` can't smuggle a capability past a `[]string` mismatch.

**Pipeline**: IP allowlist → method/path regex → checkBindMounts → checkUnsafeRestrictions → checkVolumeCreate → stripPortBindings → rewriteContainerNames → filterWorktreeVisibility → proxy. `stripPortBindings` errors are now **blocking** (a body that can't be parsed to strip host port bindings is rejected, not forwarded). `checkVolumeCreate` (bindmounts.go) rejects `POST /volumes/create` requests that bind-back a "named" volume to a host path via `driver_opts` (`device=`/`o=bind`/`type=none`) — such a volume is mounted by name, so its `Binds` source has no leading `/` and would otherwise skip `collectBindSources`' project-path enforcement, exposing arbitrary host paths (verified: `device=/` exposes host root).

#### Nested box creation (`-allownestedbox`, `security.allow_nested_box_creation`)

`checkBindMounts` normally (a) rejects any container create/update that carries `claudebox.*` labels and (b) requires every bind mount source to be within the requesting container's own `claudebox.project-path` — this is what stops an agent from using the proxied Docker socket to run `cb run` itself, since a legitimate `cb run` sets those labels and (with `provisioning.bind_claude_dir: true`) bind-mounts `~/.claude`/`~/.agents`, both outside the project.

Setting `security.allow_nested_box_creation: true` in a project's config threads a `-allownestedbox` flag into the socket-proxy launch (`EnsureSocketProxy`). When the flag is on, `checkBindMounts` runs `decideNestedBindMounts` instead of the strict path. The relaxation is **non-escalating** in a precise sense — a sibling can never gain a different project's identity, the host-port-publish privilege the requester lacks, or a host path the requester doesn't already have:
- `claudebox.project-path`, if present, must equal the requester's own project path **or be a subpath under it** (`lookupRequesterInfo`, keyed by client IP the same way `lookupProjectPath` is; the subpath check reuses `isSubpath`, so `/…/project-evil` is never treated as under `/…/project`). This covers change-boxes launched from a git worktree under the project (e.g. `<project>/.worktrees/<branch>`), which is a subpath, never an exact match. A sibling still cannot forge a *different, unrelated* project's identity.
- `claudebox.allow-port-publish`: if the request sets it truthy (see `isTruthyLabel`), the requester's own container must already carry `claudebox.allow-port-publish=true`. This label exempts a container from `-droppublishports` (see `allowsPortPublish` in `portbindings.go`) so it can bind **host** ports — a real host privilege that an unprivileged requester must not be able to mint into a sibling.
- A bind mount source outside the requester's project is allowed **iff** it is a subpath of one of the requester's **own** existing mount sources (fetched from `GET /containers/json`'s per-container `Mounts` array via `lookupRequesterInfo`). A sibling can only ever be handed a host path the requester already had — no new host path is ever exposed.
- `claudebox.worktree` / `claudebox.compose-prefix` / `claudebox.managed` are deliberately **not** pinned to the requester's values (a legit sibling for a different worktree has a different worktree label → different deterministic compose-prefix). They remain forgeable, but only *within the same project* (project-path is pinned) — a within-project isolation nuance (e.g. worktree-visibility scoping), not a host escape or cross-project break.

The same `-allownestedbox` flag also relaxes the `-blockunsafe` HostConfig check (`hostconfig.go` `checkUnsafeRestrictions` → `decideNestedHostConfig`), because cb hardens **every** box with `--cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges` (`container.go`), which the unconditional strict block would 403 on nested creation. The relaxation is the same non-escalation shape — **a sibling can never exceed the requester**:
- `CapAdd` is allowed **iff every requested capability is in the requester's OWN `CapAdd` set** (subset; cap names normalized so `NET_RAW`/`CAP_NET_RAW`/lowercase compare equal). A sibling asking for a capability the requester lacks (e.g. `SYS_ADMIN`) is rejected.
- `SecurityOpt` is allowed **iff every requested option is in the requester's OWN `SecurityOpt` set** (case-insensitive subset).
- **Everything else stays unconditionally blocked even under the flag**: `Privileged`, host `PidMode`/`NetworkMode`/`IpcMode`/`UTSMode`/`UsernsMode`/`CgroupnsMode`, `Devices`, `DeviceCgroupRules`. The requester never holds these and they are never "hardening".
- The requester's own `CapAdd`/`SecurityOpt` come from a **full** `GET /containers/<id>/json` inspect (`lookupRequesterHostConfig` → `inspectContainer`), not the `/containers/json` list used for Mounts (which omits them), keyed by client IP the same way. `decideNestedHostConfig` is a pure function (tested in `hostconfig_test.go`).

When the flag is off (the default), both `checkBindMounts` and `checkUnsafeRestrictions` run their original, unconditional strict branches (`decideUnsafeStrict` for the latter) — byte-identical, unchanged.

This is a **proxy-wide, host-wide singleton** setting: there is one shared socket proxy, so enabling the flag relaxes the check for every box sharing it, and it only takes effect the next time `EnsureSocketProxy` (re)creates the proxy (whichever project's `cb run` triggers that). A later `cb run` from a *non*-opted-in project can recreate the proxy **without** the flag. To activate:
1. Set the flag in `.claudebox/config.yaml`.
2. Rebuild the `cb` CLI **and** the proxy image: `make build && make images && make install` — `make images` runs `./cb build`, which retags `claudebox-socket-proxy:latest`. **You must run the freshly built `cb` in the next step**; a stale on-PATH `cb` lacks the Security-config threading and will recreate the proxy *without* `-allownestedbox`.
3. Force the proxy to recreate: `docker rm -f claudebox-socket-proxy`, then run `cb run` from the opted-in project (using the rebuilt binary — e.g. `./cb run` from the repo, or after `make install`).

The proxy also reads `SP_ALLOWNESTEDBOX` as the flag default — ensure it isn't stray-set truthy in the environment where the proxy container launches.

The exact regex strings in `EnsureSocketProxy` (`internal/docker/proxy.go`) are load-bearing — changes break allowed Docker API paths.

#### Per-agent provisioning (`provisioning.claude_dir_source`) + read-only rider (`provisioning.readonly_paths`)

Two mechanisms for Mode-B (Conductor-driven) agents, both empty-by-default (a plain box is unaffected when neither is configured):

- **`provisioning.claude_dir_source`** (orchestration.md §8, agent-definition.md §5.1/§11.3): the path to a **caller-materialized `.claude` directory** (`skills/`, `plugins/`, `settings.json`, a role `CLAUDE.md`; **NO credentials**) that becomes the box's *entire* `~/.claude`. cb does not assemble its contents — the orchestration/agent-def layer materializes it (typically under the worktree). When set, on box creation cb:
  1. **Copies** it into the container as `/home/agent/.claude` (container-local, writable — `claude` needs to write cache/session state), via `CopyClaudeDirFrom` (source-override of the `CopyClaudeDir` tar machinery; symlinks dereferenced). Deliberately a **copy, not a bind**, so the box's writes never flow back into the worktree source.
  2. Binds/copies **nothing else** from the host — no host `~/.claude`, `~/.agents`, global `CLAUDE.md`, `commands/`, `agents/`, or daemon/session state leaks in. This is stronger than a per-subdir overlay (which it supersedes): the whole `.claude` is purpose-built.
  3. Injects **only** `.credentials.json` (OAuth) into the running container so `claude -p` authenticates — via `FileCredentialsProvisioner`/`ProvisionFileCredentials` (a `docker exec -i` write, so the token lands **only inside the container**, never in the worktree source). The source `.credentials.json` is located by `resolveCredentialsSource` (`internal/cmd/run.go`): **in-box** (detected via `CLAUDEBOX_CONTAINER_NAME`, where the macOS keychain is unavailable) it self-inspects the outer box's own `~/.claude` bind mount (`docker.InspectMounts`, the same self-inspection pattern the proxy's `lookupRequesterInfo` uses) and reads `<source>/.credentials.json`; **on the host** it falls back to `$HOME/.claude/.credentials.json`.

     Unless `provisioning.env_auth: true` (see below), which skips step 3 entirely — no credentials file is resolved or injected.

  This takes precedence over the bind/legacy/element modes and fully owns the box's `~/.claude` (`buildContextBundle` checks `HasClaudeDirSource()` first; hook injection is skipped, like bind mode). See `ClaudeDirSourceProvisioner` + `FileCredentialsProvisioner` in `internal/docker/credentials.go`.
- **`provisioning.env_auth`** (harness issue #3): only meaningful alongside `claude_dir_source`. When true, cb skips both resolving and injecting `.credentials.json` — the box carries no credentials file at all. The caller (the orchestration daemon, holding a long-lived non-rotating `claude setup-token`) authenticates the box per `docker exec -e CLAUDE_CODE_OAUTH_TOKEN=...` instead. This avoids the failure mode where a copied `.credentials.json` forks a rotating refresh-token session that dies in the refresh race against the live source session. Default false — unset, boxes keep injecting a credentials file as described above.
- **Read-only rider** (`provisioning.readonly_paths`, orchestration.md §5.3/§8): a list of paths (relative to the project root, or absolute) bind-mounted `:ro` over the RW worktree mount in `CreateContainer` — e.g. a change's `spec.md`/`tasks.md`/declared test paths, so an Implementer agent cannot tamper with what it is graded against. Relative paths are resolved against `projectPath` in `internal/cmd/run.go` before being passed to `CreateContainer`.

### Container image (`container/` → `claudebox-agent:latest`)

- `Dockerfile`: Ubuntu 24.04, Node 22, Docker CLI+Compose, Claude Code CLI, socat, jq, ripgrep, git, build-essential, tmux, python3, Playwright/Chromium system libraries
- `dcompose-bridge`: connects agent to compose networks + socat port forwarding (env: `CLAUDEBOX_CONTAINER_NAME`)
- `docker-compose-wrapper`: intercepts `docker compose up` → auto-runs dcompose-bridge
- Entrypoint: `tail -f /dev/null` (persistent, commands via `docker exec`)
- User: `agent` UID 501:20

### Container naming (`internal/naming/naming.go`)

- `ContainerName` / `ComposePrefix`: `claudebox-<sha256(projectPath:worktree)[:12]>` — deterministic
- `ProjectImageName`: `claudebox-project-<sha256(projectPath)[:12]>:latest` — per-project, shared across worktrees
- `DetectWorktree`: uses `git rev-parse --show-toplevel`; if cwd == git root → `"main"`, otherwise `filepath.Base(cwd)`
- `GitCommonDir` / `GitCommonDirIn`: resolves shared `.git` directory for worktree support

Worktrees are created at `<git-root>/.worktrees/<branch>`.

### Config (`internal/config/config.go`)

Config file search walks upward from cwd, checking `.claudebox/config.yaml` first, then `claudebox.yaml`. `LoadFrom` overlays parsed YAML onto `Defaults()` — zero values in the overlay are ignored (fields default to hardcoded values, not zero).

```yaml
image: claudebox-agent:latest
resources: { cpus: 2, memory: 8g, tmpfs_size: 2g }
network: { expose_host_ports: [] }
env: {}
claude: { model: opus, max_turns: 50, system_prompt: "", idle_notification: true }
provisioning: { legacy_claude_dir: true, elements: [], claude_dir_source: "", readonly_paths: [], env_auth: false }
docker: { testcontainers: false }
security: { allow_nested_box_creation: false }
```

`env` VALUES support host-environment interpolation at load time: `${VAR}` / `$VAR` is expanded from the host environment (`$$` yields a literal `$`; keys are never expanded). A reference to an unset variable is a hard error naming the env key and the missing variable, e.g. `env "GH_TOKEN": references unset variable "KENTRA_BOT_GH_TOKEN"`. A variable set to empty string counts as unset (the `func(string) string` lookup can't distinguish the two).

`security.allow_nested_box_creation` defaults to false (strict — an in-box `cb run` cannot create sibling boxes). See "Nested box creation" above for the exact semantics and activation steps.

`provisioning.env_auth` defaults to false and is only meaningful alongside `claude_dir_source`: when true, cb injects NO `.credentials.json` into the box at all — the caller (e.g. the orchestration daemon) authenticates it per `docker exec -e CLAUDE_CODE_OAUTH_TOKEN=...` with a long-lived token instead. This sidesteps harness issue #3, where a copied session file forks a rotating refresh token that dies in the refresh race against the live source session.

### Container labels

All agent containers get: `claudebox.managed=true`, `claudebox.project-path`, `claudebox.compose-prefix`, `claudebox.worktree`. Testcontainers-enabled containers also get `claudebox.allow-port-publish=true`. The proxy uses these for worktree isolation filtering and port binding exceptions.

### Key env vars injected into agent containers

| Var | Value |
|-----|-------|
| `DOCKER_HOST` | `tcp://claudebox-socket-proxy:2375` |
| `COMPOSE_PROJECT_NAME` | `<compose-prefix>` |
| `CLAUDEBOX_CONTAINER_NAME` | `<container-name>` |
| `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` | `1` |

When testcontainers enabled, also: `TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal`, `TESTCONTAINERS_RYUK_DISABLED=true`.
