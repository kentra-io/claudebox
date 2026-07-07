# Bug: submodule / external worktree project directory is never bind-mounted

## Symptom
Running `cb` inside a git **submodule** (`adr-sourced-constitution`, a submodule of `harness`)
produces at container-creation time:

```
mkdir: cannot create directory '.../adr-sourced-constitution/.claude': Permission denied   (×5)
sh: cannot create .../.claude/learning/config.json: Directory nonexistent
```

The error only appears on **container creation** (the continuous-learning setup is a
one-time init step); on **reattach** the step is skipped so the error is silent — but the
container is still broken.

## What's actually wrong
The submodule's working tree is **never bind-mounted**. `docker inspect` of the broken
container:

```
WorkingDir: /Users/jony/code/kentra/harness/adr-sourced-constitution
Mounts:  .git/modules,  ~/.claude,  ~/.agents      # no worktree mount
inside:  .   drwxr-xr-x 2 root root                # empty stub, root-owned
```

Because the `-w` workdir has no backing mount, Docker materializes it as an empty dir in
the container's writable layer, owned by root. The container runs as `agent` (uid 501),
which has only `r-x` there → EACCES on `mkdir .claude`. The agent also can't see any repo
files.

This is NOT a "bind-mount one host dir into two containers" limitation — that works fine
(`~/.claude` and `~/.agents` are mounted into two live containers simultaneously).

## Root cause
`internal/cmd/run.go`:
```go
gitDir := naming.GitCommonDir()      // git rev-parse --git-common-dir (absolute)
gitRoot := gitRootFromDir(gitDir)    // = filepath.Dir(gitDir)   <-- flawed
```
`internal/docker/container.go:49-53` then mounts ONLY `gitRoot` and sets `-w projectPath`.

Assumption baked in: `filepath.Dir(git-common-dir)` == the worktree top-level containing
the cwd. True only when `.git` is a real directory at the worktree root.

Submodule walk:
| value | result |
|---|---|
| `git rev-parse --git-common-dir` | `harness/.git/modules/adr-sourced-constitution` |
| `gitRoot = filepath.Dir(...)`     | `harness/.git/modules` |
| `projectPath` (cwd)               | `harness/adr-sourced-constitution` |
| mount (gitRoot != projectPath)    | `harness/.git/modules`  ← stray mount observed |
| `-w`                              | `harness/adr-sourced-constitution` (not under mount) |

Same failure class for external `git worktree add ../feature` worktrees. Normal repos
escape because `filepath.Dir(<root>/.git)` == `<root>` (contains cwd). claudebox's own
worktrees escape because they nest under `.worktrees/` inside the repo.

## Fix
The worktree and the git metadata dir are two independent locations; mount both.

1. Mount root = `git rev-parse --show-toplevel` (the actual worktree top; contains cwd).
   Add a `naming.WorktreeRoot()` helper (the `--show-toplevel` call already exists in
   `DetectWorktreeIn`).
2. Also mount the git-common-dir **iff** it is not already inside the worktree root
   (submodule / external worktree). Replaces the accidental `.git/modules` mount with the
   precise gitdir so `.git` metadata resolves.

`container.go:49-53` becomes:
```go
mountRoot := opts.WorktreeRoot
if mountRoot == "" {
    mountRoot = opts.ProjectPath   // non-git fallback
}
args = append(args, "-v", fmt.Sprintf("%s:%s", mountRoot, mountRoot))

if opts.GitDir != "" && !isSubpath(mountRoot, opts.GitDir) {
    args = append(args, "-v", fmt.Sprintf("%s:%s", opts.GitDir, opts.GitDir))
}
```

### Design decision
Mounting the whole `gitRoot` today also exposed sibling worktrees as a side effect (comment
at container.go:45-48). Mounting `--show-toplevel` gives only the current worktree, which
is the correct, minimal scope: the only feature that ever read sibling-worktree data was
session capture, which has been removed (as has the bundled continuous-learning module —
learning now lives entirely in the host-scoped `continuous-learning-v2` system, outside
claudebox). If a future feature needs a superproject-wide mount, add it as a third,
*deliberately-derived* mount — don't rely on the `filepath.Dir` accident.

`CanonicalProjectRoot` (naming.go:76-82) uses the same `filepath.Dir(gitCommon)` trick for
image naming; harmless today (submodules fall back via `FindClaudeboxDir` walking up) but
the same latent assumption — worth a comment.

## Tests to add
- submodule: `cb` inside a submodule mounts the submodule worktree + its `.git/modules/<n>`.
- external worktree: `git worktree add ../feature` then `cb` mounts `../feature`.
- regressions: normal repo at root and in a subdir still mount the repo root.
