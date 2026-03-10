# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
make build          # Build ./cb binary
make test           # Unit tests (go test ./...)
make images         # Build Docker images (runs ./cb build)
make install        # Install to GOPATH/bin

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

### Definition of Done
- [ ] `make test` passes
- [ ] `make build` succeeds
- [ ] New/changed behavior has tests

## Architecture

Three independent build targets with separate `go.mod` files:
- **Root** (`github.com/swarmhq/claudebox`): the `cb` CLI binary, single dep `gopkg.in/yaml.v3`
- **`proxy/`**: fork of wollomatic/socket-proxy, compiled inside Docker (not locally)
- **`test/e2e/`**: E2E test suite

### CLI dispatch flow

`main.go` parses args → dispatches to `internal/cmd/*.go` → all Docker/OS calls go through `docker.Commander` interface → `RealCommander` (production) or `MockCommander` (tests).

### `cb run` orchestration (`internal/cmd/run.go`)

1. `EnsureImage` + `EnsureNetwork` run in parallel goroutines
2. `EnsureSocketProxy` runs after network is ready (proxy joins the network)
3. `CreateContainer` if not already running → `CopyClaudeDir` → `ProvisionKeychainCredentials`
4. `docker exec -it <name> claude --dangerously-skip-permissions`

### Commander interface (`internal/docker/client.go`)

All external commands go through `Commander`. Non-zero exit codes are **not** errors — `Run` returns `(stdout, stderr, exitCode, err)` where `err` is only set on exec failure.

**MockCommander** supports two result modes (both can be used together):
- **Matchers** (`[]MockMatcher`): first-match-wins by command `Name` and `ArgPat` (substring on joined args). Use for concurrent calls or when positional ordering is fragile. `Times` limits matches (0 = unlimited).
- **Sequential** (`[]MockResult`): consumed in order by index. Used as fallback when no matcher matches.

Matchers are tried first; unmatched calls fall through to sequential Results.

### Socket proxy (`proxy/` → `claudebox-socket-proxy:latest`)

Sits between agent containers and the host Docker socket. Custom flags beyond the upstream fork:
- `-rewritecontainernames`: rewrites container names in requests so agents use their `COMPOSE_PROJECT_NAME` prefix
- `-worktreevisibility`: filters `docker ps` responses to show only containers in the same worktree
- `-droppublishports`: strips port bindings from `docker run` requests

The exact regex strings in `EnsureSocketProxy` (`internal/docker/proxy.go`) are load-bearing — changes break allowed Docker API paths.

### Container naming (`internal/naming/naming.go`)

`claudebox-<sha256(projectPath:worktree)[:12]>` — deterministic. Worktree is detected via `git rev-parse --show-toplevel`; if cwd == git root, worktree is `"main"`, otherwise it's `filepath.Base(cwd)`. Worktrees are created at `<git-root>/.worktrees/<branch>`.

### Config (`internal/config/config.go`)

`claudebox.yaml` is found by walking up from cwd. `LoadFrom` overlays parsed YAML onto `Defaults()` — zero values in the overlay are ignored (fields default to hardcoded values, not zero).

### Credentials (`internal/docker/credentials.go`)

**macOS-only**: uses `security find-generic-password` to extract from Keychain. Validates JSON structure (must have `claudeAiOauth.accessToken`), then pipes into container via `docker exec -i`. Non-macOS hosts will fail at credential provisioning.

### Container labels

All agent containers get: `claudebox.managed=true`, `claudebox.project-path`, `claudebox.compose-prefix`, `claudebox.worktree`. The proxy uses these for worktree isolation filtering.

### Key env vars injected into agent containers

| Var | Value |
|-----|-------|
| `DOCKER_HOST` | `tcp://claudebox-socket-proxy:2375` |
| `COMPOSE_PROJECT_NAME` | `<compose-prefix>` |
| `CLAUDEBOX_CONTAINER_NAME` | `<container-name>` |
| `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` | `1` |
