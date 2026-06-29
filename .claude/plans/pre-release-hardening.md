# Pre-Release Hardening Plan

## Iteration 1: Security & Critical Fixes — DONE

### 1.1 Fix shell injection in credentials.go — DONE
- [x] `CopyClaudeDir`: home + containerName now passed as positional args `$1`, `$2` to `sh -c`
- [x] `CopyClaudeDir`: sed pattern now uses `sedEscape()` to escape BRE metacharacters
- [x] Added `sedEscape()` helper with test (`TestSedEscape`)
- [x] Added `TestCopyClaudeDirSpecialCharsInHome` regression test

### 1.2 Fix container name in shell command — DONE
- [x] Container name passed as `$2` positional arg, quoted as `"$2"`

---

## Iteration 2: Documentation Sync — DONE

### 2.1 Update README.md — DONE
- [x] Added `cb init`, `cb login`, `cb completion` to commands table
- [x] Fixed default model from `sonnet` to `opus` in config example
- [x] Added `idle_notification` and `session_capture` to config example

### 2.2 Update claudebox.example.yaml — DONE
- [x] Changed model from `sonnet` to `opus`
- [x] Added `session_capture: true`

### 2.3 Update CLAUDE.md — DONE
- [x] Added `InjectSessionCaptureHook` to provisioning section
- [x] Added `session_capture` to config YAML example

---

## Iteration 3: Error Handling Consistency — DONE

### 3.1 Establish error policy — DONE (codified in CLAUDE.md)

### 3.2 Apply policy to credentials.go — DONE
- [x] `json.MarshalIndent`: added comment explaining why error is safe to ignore
- [x] `MCPProvisioner.Provision`: all noop returns now have `// noop:` comments
- [x] `GitIdentityProvisioner`: added `// Best-effort:` comment on `_ = runDocker`

### 3.3 Apply policy to run.go and worktree.go — DONE
- [x] `os.MkdirAll` for sessions dir: now logs warning on failure
- [x] `os.WriteFile` for chdir hint: added `// Best-effort:` comment

### 3.4 Check list.go — DONE
- [x] `tw.Flush()` error now checked, returns exit code 1 on failure

---

## Iteration 4: Code Quality Polish — DONE

### 4.1 Refactor MCPProvisioner.Provision — SKIPPED
- MCPProvisioner is 25 lines of linear logic, splitting would over-engineer it
- Added noop comments to clarify each early return instead

### 4.2 Add provisioner ordering comment — DONE
- [x] `buildContextBundle` docstring now explains why legacy/non-legacy ordering differs

### 4.3 Improve non-macOS credential error message — DONE
- [x] Error now says "requires macOS" to clarify platform requirement

---

## Iteration 5: Final Review — DONE

- [x] `go test ./internal/...` — all pass
- [x] `go build ./...` — succeeds
- [x] No TODO/FIXME/HACK/XXX in internal/
- [x] All bare `_ =` in production code have justifying comments
- [x] Docs (CLAUDE.md, README.md, example.yaml) consistent with code
