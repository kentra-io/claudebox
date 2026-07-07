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
# WHERE TO RUN THIS: from INSIDE a claudebox box that already has
# security.allow_nested_box_creation: true for its own project (i.e.
# DOCKER_HOST already points at the shared claudebox-socket-proxy) — the
# same context this milestone was implemented in. Every check below is a
# NESTED box creation relative to that outer box, so ALL FIVE DoD items are
# gated on the proxy rebuild below — none of this is runnable until then.
#
# PRECONDITION (host-only — a box's Docker access runs *through* the proxy
# container, so it cannot replace itself):
#   1. docker build -t claudebox-socket-proxy:latest claudebox/proxy   # already built on this branch's tip; rerun if bindmounts.go changes again
#   2. docker rm -f claudebox-socket-proxy
#   3. Make sure the box invoking this script has a `cb` on PATH built from
#      this branch: cd claudebox && go build -buildvcs=false -o ~/.local/bin/cb .
#      (a stale cb won't thread the new config fields through, and
#      EnsureSocketProxy won't recreate an already-running proxy, so step 2
#      must happen before the next `cb run`/`cb worktree create` in this box)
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
CLEANUP_BRANCHES=()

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
  for b in "${CLEANUP_BRANCHES[@]}"; do
    DOCKER_HOST="$PROXY" cb worktree rm "$b" >/dev/null 2>&1
  done
}
trap cleanup EXIT

cd "$PROJECT" || { echo "FAIL: cannot cd to project $PROJECT"; exit 1; }

echo "== M2 live isolation DoD — project=$PROJECT =="
echo "cb: $(command -v cb) ($(cb --version 2>&1))"
echo "DOCKER_HOST=${DOCKER_HOST:-<unset>}"
echo

# ---------------------------------------------------------------------------
# DoD 5 — subpath rule: worktree change-boxes create successfully;
# /tmp + sibling paths still blocked.
# ---------------------------------------------------------------------------
echo "--- DoD 5: nested-box-creation project-path subpath rule ---"

BRANCH5="m2-live-smoke-5-$$"
if cb worktree create "$BRANCH5" >/tmp/m2-wt-create-5.log 2>&1; then
  CLEANUP_BRANCHES+=("$BRANCH5")
  pushd ".worktrees/$BRANCH5" >/dev/null || exit 1
  # cb run creates+provisions the sibling box, then attempts an interactive
  # `docker exec -it ... claude`, which fails fast with no real TTY here —
  # that failure is expected/irrelevant; only container creation matters.
  cb run </dev/null >/tmp/m2-run-5.log 2>&1 || true
  SIBLING_NAME=$(DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.worktree=$BRANCH5" --format '{{.Names}}' | head -1)
  if [ -n "$SIBLING_NAME" ]; then
    pass 5a "worktree subpath box '$SIBLING_NAME' created (previously 403'd on the exact-match rule) — see /tmp/m2-run-5.log"
  else
    fail 5a "no sibling container found for worktree $BRANCH5 — see /tmp/m2-run-5.log"
  fi
  popd >/dev/null
else
  fail 5a "cb worktree create failed — see /tmp/m2-wt-create-5.log"
fi

# Forged project-path outside the project (/tmp, sibling repo) — must be
# REJECTED. A minimal `docker create` (labels only, no bind mounts) is
# enough to exercise decideNestedBindMounts rule 1 directly against the
# live proxy.
declare -a CASES=(
  "tmp:/tmp/nested-smoke"
  "sibling:${PROJECT}-evil"
)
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

# ---------------------------------------------------------------------------
# DoD 1/2 — claude_dir_source: box sees ONLY the materialized skills/plugins;
# host operator scope (global CLAUDE.md, commands/, agents/) is ABSENT; and
# .credentials.json is injected into the box but never into the worktree source.
# Uses a scratch worktree with its OWN, untracked .claudebox/config.yaml (found
# first by cb's upward config walk, so it does NOT touch the project's real
# committed config).
# ---------------------------------------------------------------------------
echo "--- DoD 1/2: claude_dir_source isolation + credential injection ---"

plant_host_decoys

BRANCH12="m2-live-smoke-12-$$"
if cb worktree create "$BRANCH12" >/tmp/m2-wt-create-12.log 2>&1; then
  CLEANUP_BRANCHES+=("$BRANCH12")
  WTDIR="$PROJECT/.worktrees/$BRANCH12"
  pushd "$WTDIR" >/dev/null || exit 1

  # Materialize a purpose-built minimal .claude under the worktree (what the
  # orchestration/agent-def layer would produce). NO credentials in it.
  SRC="$WTDIR/.agent-claude"
  mkdir -p "$SRC/skills/canary-provisioned" "$SRC/plugins/canary-plugin"
  echo "# provisioned canary skill" > "$SRC/skills/canary-provisioned/SKILL.md"
  echo '{"name":"canary-plugin"}' > "$SRC/plugins/canary-plugin/plugin.json"
  echo '{"hasCompletedOnboarding":true}' > "$SRC/settings.json"
  echo "# Implementer role CLAUDE.md (materialized, not the host global)" > "$SRC/CLAUDE.md"

  mkdir -p "$WTDIR/.claudebox"
  cat > "$WTDIR/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  claude_dir_source: $SRC
EOF

  cb run </dev/null >/tmp/m2-run-12.log 2>&1 || true
  BOXNAME=$(DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.worktree=$BRANCH12" --format '{{.Names}}' | head -1)

  if [ -n "$BOXNAME" ]; then
    dexec() { DOCKER_HOST="$PROXY" docker exec "$BOXNAME" "$@" 2>&1; }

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
    fail 1a "no sibling container found for worktree $BRANCH12 — see /tmp/m2-run-12.log"
    fail 2a "no sibling container found for worktree $BRANCH12 — see /tmp/m2-run-12.log"
  fi
  popd >/dev/null
else
  fail 1a "cb worktree create failed — see /tmp/m2-wt-create-12.log"
  fail 2a "cb worktree create failed — see /tmp/m2-wt-create-12.log"
fi
echo

# ---------------------------------------------------------------------------
# DoD 3 — read-only rider: a declared path rejects writes from inside the box.
# ---------------------------------------------------------------------------
echo "--- DoD 3: read-only spec/tasks/test-path rider ---"

BRANCH3="m2-live-smoke-3-$$"
if cb worktree create "$BRANCH3" >/tmp/m2-wt-create-3.log 2>&1; then
  CLEANUP_BRANCHES+=("$BRANCH3")
  WTDIR="$PROJECT/.worktrees/$BRANCH3"
  pushd "$WTDIR" >/dev/null || exit 1

  echo "test spec" > "$WTDIR/spec.md"
  mkdir -p "$WTDIR/.claudebox"
  cat > "$WTDIR/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  readonly_paths: [spec.md]
EOF

  cb run </dev/null >/tmp/m2-run-3.log 2>&1 || true
  BOXNAME=$(DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.worktree=$BRANCH3" --format '{{.Names}}' | head -1)

  if [ -n "$BOXNAME" ]; then
    WRITE_OUT=$(DOCKER_HOST="$PROXY" docker exec "$BOXNAME" sh -c "echo tampered >> $WTDIR/spec.md" 2>&1)
    WRITE_RC=$?
    if [ $WRITE_RC -ne 0 ] && echo "$WRITE_OUT" | grep -qi "read-only"; then
      pass 3 "write to declared read-only spec.md failed as expected: $WRITE_OUT"
    else
      fail 3 "write to declared read-only spec.md did NOT fail (rc=$WRITE_RC): $WRITE_OUT"
    fi
  else
    fail 3 "no sibling container found for worktree $BRANCH3 — see /tmp/m2-run-3.log"
  fi
  popd >/dev/null
else
  fail 3 "cb worktree create failed — see /tmp/m2-wt-create-3.log"
fi
echo

echo "== Summary: $([ "$FAILED" = 1 ] && echo 'SOME CHECKS FAILED' || echo 'ALL CHECKS PASSED (DoD 1,2,3,5 live-proven; DoD 4 is the Go regression suite)') =="
exit "$FAILED"
# DoD 4 (plain-box unchanged) is proven by the Go unit suite, not this script.
