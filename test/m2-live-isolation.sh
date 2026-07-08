#!/usr/bin/env bash
# M2 live isolation DoD script (orchestration-implementation-plan.md M2).
#
# Model: per-agent provisioning via `provisioning.claude_dir_source` — the box
# gets a purpose-built minimal `.claude` COPIED in (skills/, plugins/,
# settings.json, a role CLAUDE.md; NO credentials), and only .credentials.json
# is injected separately. NO host ~/.claude is bound or copied.
#
# Exercises DoD 1-5 from the revised M2 task brief against REAL nested boxes:
#   1. claude_dir_source box sees ~/.claude/skills + ~/.claude/plugins = ONLY
#      the materialized content, and host operator scope is ABSENT — the box
#      does NOT see a host global ~/.claude/CLAUDE.md, commands/, or agents/
#      (a decoy is planted in each on the host, asserted absent in the box).
#   2. credentials present → the box can authenticate: ~/.claude/.credentials.json
#      exists in the box AND is NOT present in the claude_dir_source worktree dir.
#   3. declared read-only paths reject writes.
#   4. plain-box behavior unchanged (the Go regression suite proves this
#      directly — TestCreateContainerNoReadOnlyUnchanged / the bind-mount
#      provisioning tests).
#   5. nested-box-creation project-path subpath rule (worktree subpaths
#      allowed; /tmp + sibling-repo paths still blocked).
#
# WHY `git worktree add`, NOT `cb worktree create`: `cb worktree create` AUTO-
# RUNS `cb run` immediately, using the config resolved AT CREATION TIME — i.e.
# the committed ROOT config (bind_claude_dir), BEFORE this script can write the
# per-worktree claude_dir_source config. That box would host-bind ~/.claude and
# 403 on the bind-mount check, never reaching claude_dir_source. So every box
# step here does: git worktree add → materialize .claude + write the worktree
# config → THEN `cb run`.
#
# WHERE TO RUN THIS: from INSIDE a claudebox box that already has
# security.allow_nested_box_creation: true for its own project (i.e.
# DOCKER_HOST already points at the shared claudebox-socket-proxy).
#
# PRECONDITION (host-only — a box's Docker access runs *through* the proxy
# container, so it cannot replace itself):
#   1. docker build -t claudebox-socket-proxy:latest claudebox/proxy   # this revision CHANGED the proxy (hostconfig CapAdd/SecurityOpt relaxation) — rebuild required
#   2. docker rm -f claudebox-socket-proxy
#   3. Make sure the box invoking this script has a `cb` on PATH built from
#      this branch: cd claudebox && go build -buildvcs=false -o ~/.local/bin/cb .
#      (EnsureSocketProxy won't recreate an already-running proxy, so step 2
#      must happen before the next `cb run` in this box)
#
# Run from the project root this box was launched for (defaults to $PWD):
#   M2_TEST_PROJECT=/path/to/project bash claudebox/test/m2-live-isolation.sh
#
# Each section is independent (set -u but not -e) and prints "PASS <n>: ..."
# / "FAIL <n>: ..."; scratch worktrees + branches are cleaned up on exit.

set -uo pipefail

PROJECT="${M2_TEST_PROJECT:-$PWD}"
PROXY="tcp://claudebox-socket-proxy:2375"
DECOY="M2_HOST_DECOY_$$"   # unique marker planted into host operator scope
FAILED=0
CLEANUP_WORKTREES=()

# Decoys planted into the shared host ~/.claude — the operator scope that must
# NEVER reach a claude_dir_source box (which copies ONLY the materialized dir).
# Their absence in the box is the actual security property DoD 1 proves. All
# removed on exit.
DECOY_SKILL_DIR="$HOME/.claude/skills/zzz-m2-host-operator-decoy"
DECOY_CLAUDEMD="$HOME/.claude/CLAUDE.md"
DECOY_CMD_DIR="$HOME/.claude/commands/zzz-m2-decoy"
DECOY_AGENT_DIR="$HOME/.claude/agents/zzz-m2-decoy"
DECOY_CLAUDEMD_PREEXISTED=0

pass() { echo "PASS $1: $2"; }
fail() { echo "FAIL $1: $2"; FAILED=1; }

plant_host_decoys() {
  mkdir -p "$DECOY_SKILL_DIR" "$DECOY_CMD_DIR" "$DECOY_AGENT_DIR"
  echo "# $DECOY host operator decoy skill" > "$DECOY_SKILL_DIR/SKILL.md"
  echo "$DECOY decoy command" > "$DECOY_CMD_DIR/decoy.md"
  echo "$DECOY decoy agent" > "$DECOY_AGENT_DIR/decoy.md"
  # Only plant a decoy CLAUDE.md if the operator doesn't already have one.
  if [ -e "$DECOY_CLAUDEMD" ]; then
    DECOY_CLAUDEMD_PREEXISTED=1
  else
    echo "$DECOY host operator global CLAUDE.md" > "$DECOY_CLAUDEMD"
  fi
}

cleanup() {
  rm -rf "$DECOY_SKILL_DIR" "$DECOY_CMD_DIR" "$DECOY_AGENT_DIR" 2>/dev/null
  [ "$DECOY_CLAUDEMD_PREEXISTED" = 0 ] && rm -f "$DECOY_CLAUDEMD" 2>/dev/null
  cd "$PROJECT" 2>/dev/null || return
  for b in "${CLEANUP_WORKTREES[@]}"; do
    # Destroy the box (through the proxy), then remove the worktree + branch.
    # Key off claudebox.project-path (= the worktree dir), not claudebox.worktree
    # (which cb labels "main" for git-worktree-add worktrees — see launch_box).
    local box
    box=$(DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.project-path=$PROJECT/.worktrees/$b" --format '{{.Names}}' 2>/dev/null | head -1)
    [ -n "$box" ] && DOCKER_HOST="$PROXY" docker rm -f "$box" >/dev/null 2>&1
    git worktree remove --force "$PROJECT/.worktrees/$b" >/dev/null 2>&1
    git branch -D "$b" >/dev/null 2>&1
  done
}
trap cleanup EXIT

cd "$PROJECT" || { echo "FAIL: cannot cd to project $PROJECT"; exit 1; }

echo "== M2 live isolation DoD — project=$PROJECT =="
echo "cb: $(command -v cb) ($(cb --version 2>&1))"
echo "DOCKER_HOST=${DOCKER_HOST:-<unset>}"
echo

# Materialize a purpose-built minimal .claude (what the orchestration/agent-def
# layer would produce). NO credentials in it. $1 = target dir.
materialize_claude() {
  local src="$1"
  mkdir -p "$src/skills/canary-provisioned" "$src/plugins/canary-plugin"
  echo "# provisioned canary skill" > "$src/skills/canary-provisioned/SKILL.md"
  echo '{"name":"canary-plugin"}' > "$src/plugins/canary-plugin/plugin.json"
  echo '{"hasCompletedOnboarding":true}' > "$src/settings.json"
  echo "# Implementer role CLAUDE.md (materialized, not the host global)" > "$src/CLAUDE.md"
}

# Create a worktree via `git worktree add` (NOT `cb worktree create`, which
# auto-runs cb run against the wrong config) and register it for cleanup.
# $1 = branch. On success sets the global WT_RESULT to the worktree dir and
# returns 0; returns non-zero on failure. NOTE: must NOT be called via $(...)
# command substitution — the CLEANUP_WORKTREES registration must land in the
# parent shell, not a subshell.
make_worktree() {
  local b="$1"
  if git worktree add -b "$b" "$PROJECT/.worktrees/$b" >"/tmp/m2-wt-$b.log" 2>&1; then
    CLEANUP_WORKTREES+=("$b")
    WT_RESULT="$PROJECT/.worktrees/$b"
    return 0
  fi
  return 1
}

# Launch a box in a prepared worktree and echo its container name.
# $1 = worktree dir, $2 = branch, $3 = run-log path.
#
# Look the box up by its claudebox.project-path label, which equals the
# worktree's absolute dir ($wtdir, 1:1 host↔box) — NOT claudebox.worktree:
# cb currently labels claudebox.worktree=main for `git worktree add -b`-created
# worktrees (a separate pre-existing quirk, out of M2 scope), so filtering on
# the branch name returns empty. The project-path key sidesteps it.
launch_box() {
  local wtdir="$1" b="$2" runlog="$3"
  ( cd "$wtdir" && cb run </dev/null >"$runlog" 2>&1 ) || true
  DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.project-path=$wtdir" --format '{{.Names}}' | head -1
}

# ---------------------------------------------------------------------------
# DoD 1/2 — claude_dir_source: box sees ONLY the materialized skills/plugins;
# host operator scope (global CLAUDE.md, commands/, agents/) is ABSENT; and
# .credentials.json is injected into the box but never into the worktree source.
# ---------------------------------------------------------------------------
echo "--- DoD 1/2: claude_dir_source isolation + credential injection ---"

plant_host_decoys

B12="m2-live-smoke-12-$$"
if make_worktree "$B12"; then
  WT12="$WT_RESULT"
  SRC="$WT12/.agent-claude"
  materialize_claude "$SRC"
  mkdir -p "$WT12/.claudebox"
  cat > "$WT12/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  claude_dir_source: $SRC
EOF

  BOX=$(launch_box "$WT12" "$B12" /tmp/m2-run-12.log)
  if [ -n "$BOX" ]; then
    dexec() { DOCKER_HOST="$PROXY" docker exec "$BOX" "$@" 2>&1; }

    # DoD 1a — skills = ONLY the materialized canary.
    BOX_SKILLS=$(dexec ls /home/agent/.claude/skills)
    OTHER_SKILLS=$(echo "$BOX_SKILLS" | grep -v '^canary-provisioned$' || true)
    if echo "$BOX_SKILLS" | grep -q '^canary-provisioned$' && [ -z "$OTHER_SKILLS" ]; then
      pass 1a "box ~/.claude/skills contains ONLY the materialized skill: $BOX_SKILLS"
    else
      fail 1a "expected only 'canary-provisioned' in ~/.claude/skills, got: $BOX_SKILLS"
    fi

    # DoD 1b — plugins = ONLY the materialized canary.
    BOX_PLUGINS=$(dexec ls /home/agent/.claude/plugins)
    OTHER_PLUGINS=$(echo "$BOX_PLUGINS" | grep -v '^canary-plugin$' || true)
    if echo "$BOX_PLUGINS" | grep -q '^canary-plugin$' && [ -z "$OTHER_PLUGINS" ]; then
      pass 1b "box ~/.claude/plugins contains ONLY the materialized plugin: $BOX_PLUGINS"
    else
      fail 1b "expected only 'canary-plugin' in ~/.claude/plugins, got: $BOX_PLUGINS"
    fi

    # DoD 1c/d/e — host operator scope absent: the DECOY marker must not appear
    # anywhere in the box's ~/.claude (global CLAUDE.md, commands/, agents/).
    LEAK=$(dexec grep -rl "$DECOY" /home/agent/.claude 2>/dev/null || true)
    if [ -z "$LEAK" ]; then
      pass 1c "host operator scope absent: no decoy marker '$DECOY' anywhere in box ~/.claude (global CLAUDE.md, commands/, agents/ not copied)"
    else
      fail 1c "host operator scope LEAKED into the box (decoy '$DECOY' found in): $LEAK"
    fi
    # And the box's CLAUDE.md is the materialized role one.
    if dexec cat /home/agent/.claude/CLAUDE.md | grep -q "Implementer role"; then
      pass 1d "box ~/.claude/CLAUDE.md is the materialized role file, not the host global"
    else
      fail 1d "box ~/.claude/CLAUDE.md is not the materialized role file: $(dexec cat /home/agent/.claude/CLAUDE.md)"
    fi

    # DoD 2 — credentials injected into the box, absent from the worktree source.
    if dexec test -f /home/agent/.claude/.credentials.json; then
      pass 2a "box ~/.claude/.credentials.json present (agent can authenticate)"
    else
      fail 2a "box ~/.claude/.credentials.json MISSING — see /tmp/m2-run-12.log"
    fi
    if [ ! -e "$SRC/.credentials.json" ]; then
      pass 2b "credentials NOT written into the worktree claude_dir_source dir ($SRC)"
    else
      fail 2b "credentials LEAKED into the worktree source dir: $SRC/.credentials.json exists"
    fi
  else
    fail 1a "no sibling container found for worktree $B12 — see /tmp/m2-run-12.log"
    fail 2a "no sibling container found for worktree $B12 — see /tmp/m2-run-12.log"
  fi
else
  fail 1a "git worktree add failed — see /tmp/m2-wt-$B12.log"
fi
echo

# ---------------------------------------------------------------------------
# DoD 3 — read-only rider: a declared path rejects writes from inside the box.
# Also claude_dir_source (so no host bind); adds readonly_paths.
# ---------------------------------------------------------------------------
echo "--- DoD 3: read-only spec/tasks/test-path rider ---"

B3="m2-live-smoke-3-$$"
if make_worktree "$B3"; then
  WT3="$WT_RESULT"
  SRC3="$WT3/.agent-claude"
  materialize_claude "$SRC3"
  echo "test spec" > "$WT3/spec.md"
  mkdir -p "$WT3/.claudebox"
  cat > "$WT3/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  claude_dir_source: $SRC3
  readonly_paths: [spec.md]
EOF

  BOX3=$(launch_box "$WT3" "$B3" /tmp/m2-run-3.log)
  if [ -n "$BOX3" ]; then
    WRITE_OUT=$(DOCKER_HOST="$PROXY" docker exec "$BOX3" sh -c "echo tampered >> $WT3/spec.md" 2>&1)
    WRITE_RC=$?
    if [ $WRITE_RC -ne 0 ] && echo "$WRITE_OUT" | grep -qi "read-only"; then
      pass 3 "write to declared read-only spec.md failed as expected: $WRITE_OUT"
    else
      fail 3 "write to declared read-only spec.md did NOT fail (rc=$WRITE_RC): $WRITE_OUT"
    fi
  else
    fail 3 "no sibling container found for worktree $B3 — see /tmp/m2-run-3.log"
  fi
else
  fail 3 "git worktree add failed — see /tmp/m2-wt-$B3.log"
fi
echo

# ---------------------------------------------------------------------------
# DoD 5 — subpath rule: a worktree change-box (project-path label is a SUBPATH
# of the requester's project) creates successfully; /tmp + sibling paths still
# blocked. The positive box also uses claude_dir_source (no host bind) — so
# reaching a successfully-created box also exercises Fix 1 (the CapAdd/
# SecurityOpt hostconfig relaxation) and the bind-mount subpath rule together.
# ---------------------------------------------------------------------------
echo "--- DoD 5: nested-box-creation project-path subpath rule ---"

B5="m2-live-smoke-5-$$"
if make_worktree "$B5"; then
  WT5="$WT_RESULT"
  SRC5="$WT5/.agent-claude"
  materialize_claude "$SRC5"
  mkdir -p "$WT5/.claudebox"
  cat > "$WT5/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  claude_dir_source: $SRC5
EOF

  BOX5=$(launch_box "$WT5" "$B5" /tmp/m2-run-5.log)
  if [ -n "$BOX5" ]; then
    pass 5a "worktree subpath box '$BOX5' created (project-path label is a subpath; previously 403'd on the exact-match rule) — see /tmp/m2-run-5.log"
  else
    fail 5a "no sibling container found for worktree $B5 — see /tmp/m2-run-5.log"
  fi
else
  fail 5a "git worktree add failed — see /tmp/m2-wt-$B5.log"
fi

# Forged project-path outside the requester's project — must be REJECTED. A
# minimal `docker create` (labels only, no bind mounts) exercises
# decideNestedBindMounts rule 1 directly against the live proxy.
#
# The sibling decoy must be a true sibling of the REQUESTER's OWN project-path,
# not of $PROJECT: cb is launched rooted at the harness (claudebox is a
# submodule), so the requester's project-path is the harness ROOT
# (e.g. /Users/jony/code/kentra/harness), and $PROJECT (the claudebox dir) is a
# CHILD of it. Forging "${PROJECT}-evil" (= .../harness/claudebox-evil) would be
# a legitimate child of the requester's project → correctly ACCEPTED, a false
# failure. Derive the requester's real project-path at runtime and forge a
# sibling of THAT (crosses the separator boundary → must be BLOCKED).
REQ=$(DOCKER_HOST="$PROXY" docker inspect "${CLAUDEBOX_CONTAINER_NAME:-}" \
  --format '{{index .Config.Labels "claudebox.project-path"}}' 2>/dev/null)

declare -a CASES=("tmp:/tmp/nested-smoke")
if [ -z "$REQ" ]; then
  fail 5-req "could not derive the requester's own claudebox.project-path (CLAUDEBOX_CONTAINER_NAME='${CLAUDEBOX_CONTAINER_NAME:-<unset>}') — run this from inside a claudebox box; skipping the sibling-forge case"
else
  echo "requester project-path: $REQ"
  # e.g. /Users/jony/code/kentra/harness-evil — separator-boundary prefix
  # attack on the requester's OWN project, must be BLOCKED.
  CASES+=("sibling:${REQ}-evil")
fi

for CASE in "${CASES[@]}"; do
  CASE_NAME="${CASE%%:*}"; PATHVAL="${CASE#*:}"
  OUT=$(DOCKER_HOST="$PROXY" docker create \
    --label "claudebox.managed=true" \
    --label "claudebox.project-path=$PATHVAL" \
    claudebox-agent:latest 2>&1)
  RC=$?
  if [ $RC -ne 0 ]; then
    pass "5-$CASE_NAME" "forged project-path '$PATHVAL' rejected: $OUT"
  else
    fail "5-$CASE_NAME" "forged project-path '$PATHVAL' was ACCEPTED (container $OUT) — should have been blocked"
    DOCKER_HOST="$PROXY" docker rm -f "$OUT" >/dev/null 2>&1
  fi
done
echo

echo "== Summary: $([ "$FAILED" = 1 ] && echo 'SOME CHECKS FAILED' || echo 'ALL CHECKS PASSED (DoD 1,2,3,5 live-proven; DoD 4 is the Go regression suite)') =="
exit "$FAILED"
# DoD 4 (plain-box unchanged) is proven by the Go unit suite, not this script.
