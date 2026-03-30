#!/bin/bash
# Continuous Learning - Session Guardian
#
# Three-gate system controlling when observer analysis cycles run.
# Called by observer-loop.sh before spawning analysis.
#
# Gate 1: Active hours (skip outside configured window)
# Gate 2: Cooldown (prevent rapid re-analysis)
# Gate 3: Idle detection (skip when user is idle)
#
# Exit 0 = proceed, Exit 1 = skip this cycle

set -e

# ─────────────────────────────────────────────
# Configuration (env vars with defaults)
# ─────────────────────────────────────────────

ACTIVE_START="${CLV2_ACTIVE_START:-0800}"
ACTIVE_END="${CLV2_ACTIVE_END:-2300}"
OBSERVER_INTERVAL_SECONDS="${CLV2_OBSERVER_INTERVAL:-300}"
IDLE_THRESHOLD_SECONDS="${CLV2_IDLE_THRESHOLD:-1800}"

# Learning dir must be set by caller
if [ -z "${LEARNING_DIR:-}" ]; then
  echo "[session-guardian] LEARNING_DIR not set" >&2
  exit 1
fi

# ─────────────────────────────────────────────
# Gate 1: Time window check
# ─────────────────────────────────────────────

if [ "$ACTIVE_START" != "0" ] || [ "$ACTIVE_END" != "0" ]; then
  NOW_HHMM=$(date +%H%M)

  if [ "$ACTIVE_START" -le "$ACTIVE_END" ]; then
    # Normal window (e.g., 0800-2300)
    if [ "$NOW_HHMM" -lt "$ACTIVE_START" ] || [ "$NOW_HHMM" -gt "$ACTIVE_END" ]; then
      exit 1
    fi
  else
    # Overnight window (e.g., 2200-0600)
    if [ "$NOW_HHMM" -lt "$ACTIVE_START" ] && [ "$NOW_HHMM" -gt "$ACTIVE_END" ]; then
      exit 1
    fi
  fi
fi

# ─────────────────────────────────────────────
# Gate 2: Cooldown (prevent rapid re-analysis)
# ─────────────────────────────────────────────

COOLDOWN_FILE="${LEARNING_DIR}/.last-analysis"

if [ -f "$COOLDOWN_FILE" ]; then
  last_run=$(cat "$COOLDOWN_FILE" 2>/dev/null || echo 0)
  now=$(date +%s)
  elapsed=$((now - last_run))
  if [ "$elapsed" -lt "$OBSERVER_INTERVAL_SECONDS" ]; then
    exit 1
  fi
fi

# ─────────────────────────────────────────────
# Gate 3: Idle detection
# ─────────────────────────────────────────────

_get_idle_seconds() {
  # macOS
  if command -v ioreg >/dev/null 2>&1; then
    idle_ns=$(ioreg -c IOHIDSystem -d 4 2>/dev/null | grep HIDIdleTime | head -1 | awk '{print $NF}')
    if [ -n "$idle_ns" ]; then
      echo $((idle_ns / 1000000000))
      return 0
    fi
  fi

  # Linux (X11)
  if command -v xprintidle >/dev/null 2>&1; then
    idle_ms=$(xprintidle 2>/dev/null || true)
    if [ -n "$idle_ms" ]; then
      echo $((idle_ms / 1000))
      return 0
    fi
  fi

  # Cannot detect idle — fail open (allow analysis)
  echo 0
  return 0
}

idle_seconds=$(_get_idle_seconds)
if [ "$idle_seconds" -ge "$IDLE_THRESHOLD_SECONDS" ]; then
  exit 1
fi

# All gates passed
exit 0
