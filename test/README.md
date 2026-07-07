# Claudebox Tests

## Prerequisites

- Docker Desktop running
- macOS with Claude credentials in Keychain (`claude auth login`)
- Claudebox images built (`cb build`)
- Node.js (for building the TypeScript CLI)

## E2E Tests

End-to-end tests that exercise the real `cb` CLI against real Docker infrastructure. They invoke the binary directly, assert on stdout/stderr/exit codes, and verify Docker container state.

```
cd test/e2e
go test -v -short    # skip Claude API call
go test -v           # full suite (makes a real Claude API call)
```

### What's tested

| Test | What it proves |
|------|---------------|
| `TestHelp` | `cb --help` exits 0, output contains "claudebox" |
| `TestRunCreatesContainer` | Container created with `~/.claude` and `.credentials.json` |
| `TestRunReusesContainer` | Second `cb run` reuses existing container |
| `TestShellWorks` | `docker exec echo hello` works inside container |
| `TestList` | `cb list` shows the running container |
| `TestClaudeAuthenticated` | `claude --print` works inside container (real API call) |
| `TestProxyRunning` | Socket proxy is running and reachable from container |
| `TestDestroy` | `cb destroy` removes all managed containers |

### Flags

- `-short` — skip `TestClaudeAuthenticated` (avoids real API call / cost)
- `-run <regex>` — run specific tests (each test self-provisions if needed)
- `-count=1` — disable test caching

## M2 live isolation DoD (`test/m2-live-isolation.sh`)

Exercises the nested-box-creation project-path subpath rule and the
per-agent skills/plugins overlay + read-only rider (orchestration.md §8)
against real nested boxes. Must be run from inside a claudebox box whose
project already has `security.allow_nested_box_creation: true`, using scratch
git worktrees so it never touches the real project's committed config. See
the script's own header comment for the full precondition (the shared
`claudebox-socket-proxy` container must be rebuilt + recreated from the
host first) and exact usage.
