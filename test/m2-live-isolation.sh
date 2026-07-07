#!/usr/bin/env bash
# M2 live isolation DoD script (orchestration-implementation-plan.md M2).
#
# Exercises DoD 1-5 from the M2 task brief against REAL nested claudebox
# boxes:
#   1. overlay hides host-operator skills/plugins
#   2. worktree-channel skills still discovered
#   3. declared read-only paths reject writes
#   4. plain-box behavior unchanged (implicit: only touched by the smoke
#      boxes below; the Go regression suite proves this directly, see
#      TestCreateContainerNoOverlayUnchanged)
#   5. nested-box-creation project-path subpath rule (worktree subpaths
#      allowed; /tmp + sibling-repo paths still blocked)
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
FAILED=0
CLEANUP_BRANCHES=()

# A decoy skill planted into the shared host ~/.claude/skills (the operator
# scope that WOULD leak into a bind_claude_dir box without an overlay). DoD 1
# asserts the overlay SHADOWS it — planting it is what gives the "only the
# provisioned skill is visible" check teeth even when the operator's real
# skills dir happens to be empty (the verifier's DoD-1 gap). Removed on exit.
DECOY_SKILL_DIR="$HOME/.claude/skills/zzz-m2-host-operator-decoy"

pass() { echo "PASS $1: $2"; }
fail() { echo "FAIL $1: $2"; FAILED=1; }

cleanup() {
  rm -rf "$DECOY_SKILL_DIR" 2>/dev/null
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
# DoD 1/2 — per-agent overlay: host operator scope absent; worktree-channel
# skills still discovered. Uses a scratch worktree with its OWN, untracked
# .claudebox/config.yaml (found first by cb's upward config walk, so it does
# NOT touch the project's real committed config) carrying
# security.allow_nested_box_creation + the overlay paths.
# ---------------------------------------------------------------------------
echo "--- DoD 1/2: skills/plugins overlay ---"

BRANCH12="m2-live-smoke-12-$$"
if cb worktree create "$BRANCH12" >/tmp/m2-wt-create-12.log 2>&1; then
  CLEANUP_BRANCHES+=("$BRANCH12")
  WTDIR="$PROJECT/.worktrees/$BRANCH12"
  pushd "$WTDIR" >/dev/null || exit 1

  OVERLAY_ROOT="$WTDIR/.m2-overlay"
  mkdir -p "$OVERLAY_ROOT/skills/canary-provisioned" "$OVERLAY_ROOT/plugins"
  echo "# provisioned canary skill" > "$OVERLAY_ROOT/skills/canary-provisioned/SKILL.md"

  # Plant a decoy host-operator skill in the shared ~/.claude/skills. With
  # bind_claude_dir this dir is bind-mounted into the box, so WITHOUT the
  # overlay the box would see this decoy; the overlay must SHADOW it. Its
  # absence in the box (asserted below) is the actual security property.
  mkdir -p "$DECOY_SKILL_DIR"
  echo "# host operator decoy skill (should be shadowed by the overlay)" > "$DECOY_SKILL_DIR/SKILL.md"

  # A worktree-channel skill (lives in the project tree, not the overlay) —
  # must survive the overlay untouched.
  mkdir -p "$WTDIR/.claude/skills/canary-worktree"
  echo "# worktree-channel canary skill" > "$WTDIR/.claude/skills/canary-worktree/SKILL.md"

  mkdir -p "$WTDIR/.claudebox"
  cat > "$WTDIR/.claudebox/config.yaml" <<EOF
security:
  allow_nested_box_creation: true
provisioning:
  bind_claude_dir: true
  skills_overlay: $OVERLAY_ROOT/skills
  plugins_overlay: $OVERLAY_ROOT/plugins
EOF

  cb run </dev/null >/tmp/m2-run-12.log 2>&1 || true
  BOXNAME=$(DOCKER_HOST="$PROXY" docker ps -a --filter "label=claudebox.worktree=$BRANCH12" --format '{{.Names}}' | head -1)

  if [ -n "$BOXNAME" ]; then
    HOST_SKILLS=$(DOCKER_HOST="$PROXY" docker exec "$BOXNAME" ls /home/agent/.claude/skills 2>&1)
    OTHER_SKILLS=$(echo "$HOST_SKILLS" | grep -v '^canary-provisioned$' || true)
    # The decoy MUST be absent (overlay shadows host operator scope) and the
    # provisioned skill MUST be present and sole — both halves prove replacement.
    if echo "$HOST_SKILLS" | grep -q '^zzz-m2-host-operator-decoy$'; then
      fail 1 "host-operator decoy skill LEAKED into the box (overlay did not shadow host scope): $HOST_SKILLS"
    elif echo "$HOST_SKILLS" | grep -q '^canary-provisioned$' && [ -z "$OTHER_SKILLS" ]; then
      pass 1 "overlay shadows host scope: decoy absent, box's ~/.claude/skills contains ONLY the provisioned skill: $HOST_SKILLS"
    else
      fail 1 "expected only 'canary-provisioned' (decoy shadowed) in ~/.claude/skills, got: $HOST_SKILLS"
    fi

    WT_SKILLS=$(DOCKER_HOST="$PROXY" docker exec "$BOXNAME" ls "$WTDIR/.claude/skills" 2>&1)
    if echo "$WT_SKILLS" | grep -q '^canary-worktree$'; then
      pass 2 "worktree-channel skill still discovered at $WTDIR/.claude/skills: $WT_SKILLS"
    else
      fail 2 "worktree-channel skill NOT discovered: $WT_SKILLS"
    fi
  else
    fail 1 "no sibling container found for worktree $BRANCH12 — see /tmp/m2-run-12.log"
    fail 2 "no sibling container found for worktree $BRANCH12 — see /tmp/m2-run-12.log"
  fi
  popd >/dev/null
else
  fail 1 "cb worktree create failed — see /tmp/m2-wt-create-12.log"
  fail 2 "cb worktree create failed — see /tmp/m2-wt-create-12.log"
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
  bind_claude_dir: true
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
