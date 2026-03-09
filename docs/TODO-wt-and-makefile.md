# TODO: wt-and-makefile branch

## Status

Partially complete. Blocked by Go not being installed in the claudebox agent container
(entrypoint is `tail -f /dev/null`, PATH is empty). The test hook runs `make test` → `go test ./...`
and fails with exit 127. All code changes written are correct but unverifiable here.

**To run tests:** work from the host or a container with Go installed.

---

## Completed

- [x] **Makefile: `make` shows help** — added `## description` annotations to all targets,
  set `.DEFAULT_GOAL := help`. Running `make` with no arguments now lists all commands.

- [x] **`cb wt prune`** — added `prune` case to `WorktreeCommand` dispatcher and implemented
  `worktreePrune()` in `internal/cmd/worktree.go`. Parses `git worktree list --porcelain`,
  finds worktrees under `.worktrees/` whose branches are merged into HEAD, removes each
  worktree and deletes its branch. Reports count at end.

---

## Remaining

### 1. Rename module namespace `github.com/swarmhq/claudebox` → `kentra.io/claudebox`

14 files need updating:

**`go.mod`** (1 file):
```
module kentra.io/claudebox
```

**Go source files** (13 files) — replace all import paths:
- `main.go`
- `internal/cmd/cmd.go`
- `internal/cmd/run.go`
- `internal/cmd/run_test.go`
- `internal/cmd/shell.go`
- `internal/cmd/attach.go`
- `internal/cmd/list.go`
- `internal/cmd/list_test.go`
- `internal/cmd/destroy.go`
- `internal/cmd/build.go`
- `internal/cmd/build_test.go`
- `internal/cmd/worktree.go` (already updated in this branch)
- `internal/docker/container.go`
- `internal/docker/container_test.go`

Command to apply:
```bash
find . -name "*.go" -o -name "go.mod" | xargs sed -i \
  's|github.com/swarmhq/claudebox|kentra.io/claudebox|g'
```

### 2. Update `main.go` help text

Add `prune` to the worktree usage line:
```
cb worktree prune              Remove all merged worktrees
```

### 3. Shell autocomplete (`cb completion [bash|zsh|fish]`)

Add a `completion` command to `main.go` dispatch and implement
`internal/cmd/completion.go`. User specifically requested worktree subcommand
completion (merge, rm, prune with branch-name arguments).

**Design:**
- `cb completion bash` / `cb completion zsh` / `cb completion fish` prints the
  completion script to stdout; user pipes to a file or sources it directly.
- Dynamic completions for branch arguments shell out to `git worktree list --porcelain`
  and `git branch` to list candidate names.

**Bash completion sketch:**
```bash
_cb_worktree_branches() {
    git worktree list --porcelain 2>/dev/null \
      | awk '/^branch / { sub("refs/heads/",""); print $2 }'
}

_cb() {
    local cur prev words
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    case "${COMP_WORDS[1]}" in
      worktree|wt)
        case "$prev" in
          worktree|wt)
            COMPREPLY=($(compgen -W "create ls list merge rm remove prune" -- "$cur"))
            ;;
          merge|rm|remove)
            COMPREPLY=($(compgen -W "$(_cb_worktree_branches)" -- "$cur"))
            ;;
        esac
        ;;
      destroy|rm)
        # complete container names
        COMPREPLY=($(compgen -W "$(cb list 2>/dev/null)" -- "$cur"))
        ;;
      *)
        COMPREPLY=($(compgen -W "run shell attach list ls destroy rm build worktree wt completion" -- "$cur"))
        ;;
    esac
}
complete -F _cb cb
```

**Zsh** — wrap the bash function or implement `_cb` using zsh `compadd`.

**Fish** — emit `complete -c cb ...` lines.

**New files/changes:**
- `internal/cmd/completion.go` — `CompletionCommand(shell string) int`
- `main.go` — add `case "completion":` dispatch, add to help text

---

## Hook / environment note

The `.claude/hooks/run-tests.sh` hook blocks all `.go` edits when Go is not in PATH.
To make it resilient in container environments:

```bash
if [[ "$FILE_PATH" == *.go ]]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "Warning: go not found in PATH, skipping tests." >&2
    exit 0
  fi
  cd "$CLAUDE_PROJECT_DIR" && make test 2>&1
  ...
```

Or install Go in the agent image (`container/Dockerfile`) if Go development inside
claudebox containers is a regular workflow.
