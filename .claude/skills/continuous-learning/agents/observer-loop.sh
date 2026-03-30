#!/usr/bin/env bash
# Continuous Learning - Observer Loop (project-scoped)
#
# Background daemon that periodically analyzes observations.jsonl
# and generates instinct files from detected patterns.
#
# All storage lives under <git-root>/.claude/learning/ — no global paths.
#
# Signals:
#   SIGUSR1 — trigger immediate analysis (respects cooldown + re-entrancy)
#   SIGTERM/SIGINT — graceful shutdown

set +e
unset CLAUDECODE

# ─────────────────────────────────────────────
# Resolve project paths
# ─────────────────────────────────────────────

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=../scripts/resolve-root.sh
source "${SCRIPT_DIR}/../scripts/resolve-root.sh"

_clv2_ensure_dirs

# ─────────────────────────────────────────────
# Path variables (env overrides from start-observer.sh)
# ─────────────────────────────────────────────

PID_FILE="${PID_FILE:-${LEARNING_DIR}/.observer.pid}"
LOG_FILE="${LOG_FILE:-${LEARNING_DIR}/observer.log}"
OBSERVATIONS_FILE="${OBSERVATIONS_FILE:-${LEARNING_DIR}/observations.jsonl}"
INSTINCTS_DIR="${INSTINCTS_DIR:-${LEARNING_DIR}/instincts/personal}"
PROJECT_NAME="${PROJECT_NAME:-$(basename "$GIT_ROOT")}"

# ─────────────────────────────────────────────
# Tunables
# ─────────────────────────────────────────────

MIN_OBSERVATIONS="${MIN_OBSERVATIONS:-20}"
ANALYSIS_COOLDOWN="${CLV2_ANALYSIS_COOLDOWN:-60}"
SLEEP_INTERVAL="${OBSERVER_INTERVAL_SECONDS:-300}"
MAX_ANALYSIS_LINES="${CLV2_MAX_ANALYSIS_LINES:-500}"
WATCHDOG_TIMEOUT="${CLV2_WATCHDOG_TIMEOUT:-120}"

# ─────────────────────────────────────────────
# State
# ─────────────────────────────────────────────

ANALYZING=0
LAST_ANALYSIS_TIME=0

# ─────────────────────────────────────────────
# Logging helper
# ─────────────────────────────────────────────

log() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*" >> "$LOG_FILE"
}

# ─────────────────────────────────────────────
# Cleanup on exit
# ─────────────────────────────────────────────

cleanup() {
  log "Observer shutting down (PID $$)"
  rm -f "$PID_FILE"
  exit 0
}

trap cleanup TERM INT

# ─────────────────────────────────────────────
# Prune instincts (remove low-confidence stale ones)
# ─────────────────────────────────────────────

prune_instincts() {
  if [ ! -d "$INSTINCTS_DIR" ]; then
    return
  fi

  local count
  count=$(find "$INSTINCTS_DIR" -name "*.md" -type f 2>/dev/null | wc -l | tr -d ' ')

  # Only prune if we have a lot of instincts
  if [ "$count" -lt 50 ]; then
    return
  fi

  log "Pruning instincts (count: $count)"

  # Remove instincts older than 30 days with confidence < 0.4
  find "$INSTINCTS_DIR" -name "*.md" -type f -mtime +30 2>/dev/null | while read -r f; do
    local conf
    conf=$(grep -m1 'confidence:' "$f" 2>/dev/null | sed 's/[^0-9.]//g')
    if [ -n "$conf" ] && awk "BEGIN{exit !($conf < 0.4)}" 2>/dev/null; then
      log "Pruning low-confidence instinct: $(basename "$f") (confidence: $conf)"
      rm -f "$f"
    fi
  done
}

# ─────────────────────────────────────────────
# Core analysis function
# ─────────────────────────────────────────────

analyze_observations() {
  # Re-entrancy guard (#521)
  if [ "$ANALYZING" -eq 1 ]; then
    log "Analysis already in progress, skipping"
    return
  fi

  # Cooldown throttle
  local now
  now=$(date +%s)
  local elapsed=$((now - LAST_ANALYSIS_TIME))
  if [ "$elapsed" -lt "$ANALYSIS_COOLDOWN" ]; then
    log "Cooldown active (${elapsed}s < ${ANALYSIS_COOLDOWN}s), skipping"
    return
  fi

  # Check observations file exists and has content
  if [ ! -f "$OBSERVATIONS_FILE" ]; then
    log "No observations file yet"
    return
  fi

  local obs_count
  obs_count=$(wc -l < "$OBSERVATIONS_FILE" 2>/dev/null | tr -d ' ')

  if [ "$obs_count" -lt "$MIN_OBSERVATIONS" ]; then
    log "Not enough observations (${obs_count} < ${MIN_OBSERVATIONS})"
    return
  fi

  # Windows detection — skip if no proper shell
  if [ -n "${COMSPEC:-}" ] && [ -z "${MSYSTEM:-}" ]; then
    log "Windows without MSYS detected, skipping analysis"
    return
  fi

  # Run session guardian gates
  if [ -x "${SCRIPT_DIR}/session-guardian.sh" ]; then
    if ! LEARNING_DIR="$LEARNING_DIR" "${SCRIPT_DIR}/session-guardian.sh" 2>>"$LOG_FILE"; then
      log "Session guardian blocked analysis"
      return
    fi
  fi

  ANALYZING=1
  log "Starting analysis (${obs_count} observations)"

  # Tail-based sampling: take last N lines
  local sample_file
  sample_file=$(mktemp "${LEARNING_DIR}/.obs-sample.XXXXXX")
  tail -n "$MAX_ANALYSIS_LINES" "$OBSERVATIONS_FILE" > "$sample_file"

  # Build analysis prompt
  local prompt_file
  prompt_file=$(mktemp "${LEARNING_DIR}/.obs-prompt.XXXXXX")

  cat > "$prompt_file" <<PROMPT
You are the observer agent for project "${PROJECT_NAME}".
Analyze the following tool-use observations and detect behavioral patterns.

Write any new instincts as individual .md files to: ${INSTINCTS_DIR}/
Read existing instincts from that directory first to avoid duplicates.
If an existing instinct matches a new observation, update its confidence and evidence.

Each instinct file must use this format:
---
id: kebab-case-identifier
trigger: "when [condition]"
confidence: 0.3-0.85
domain: "code-style|testing|git|debugging|workflow|architecture|infrastructure"
source: "session-observation"
---

# Human Readable Title

## Action
What to do when the trigger fires.

## Evidence
- Observed N instances of [pattern]
- First seen: [date]
- Last seen: [date]

Rules:
- Only create instincts for clear patterns with 3+ observations
- One instinct per pattern (atomic)
- Be conservative — do not create instincts for one-off events
- Do NOT include raw code or secrets in instinct files
- All instincts are project-scoped

--- BEGIN OBSERVATIONS ---
$(cat "$sample_file")
--- END OBSERVATIONS ---
PROMPT

  # Run analysis with watchdog timeout
  local analysis_pid
  (
    ECC_SKIP_OBSERVE=1 ECC_HOOK_PROFILE=minimal \
      claude --model haiku --max-turns 10 --print \
      --allowedTools "Read,Write" \
      < "$prompt_file" >> "$LOG_FILE" 2>&1
  ) &
  analysis_pid=$!

  # Watchdog: kill if it runs too long
  (
    sleep "$WATCHDOG_TIMEOUT"
    if kill -0 "$analysis_pid" 2>/dev/null; then
      log "Watchdog: killing analysis (exceeded ${WATCHDOG_TIMEOUT}s)"
      kill "$analysis_pid" 2>/dev/null
    fi
  ) &
  local watchdog_pid=$!

  # Wait for analysis to finish
  wait "$analysis_pid" 2>/dev/null
  local exit_code=$?

  # Clean up watchdog
  kill "$watchdog_pid" 2>/dev/null
  wait "$watchdog_pid" 2>/dev/null

  # Clean up temp files
  rm -f "$sample_file" "$prompt_file"

  if [ "$exit_code" -eq 0 ]; then
    log "Analysis completed successfully"
  else
    log "Analysis exited with code $exit_code"
  fi

  # Archive observations after analysis
  local archive_file="${LEARNING_DIR}/observations.archive/$(date +%Y%m%d-%H%M%S).jsonl"
  mv "$OBSERVATIONS_FILE" "$archive_file" 2>/dev/null
  touch "$OBSERVATIONS_FILE"
  log "Archived observations to $(basename "$archive_file")"

  # Update cooldown timestamp
  LAST_ANALYSIS_TIME=$(date +%s)
  echo "$LAST_ANALYSIS_TIME" > "${LEARNING_DIR}/.last-analysis"

  ANALYZING=0
}

# ─────────────────────────────────────────────
# SIGUSR1 handler — trigger immediate analysis
# ─────────────────────────────────────────────

on_usr1() {
  log "Received SIGUSR1 — triggering analysis"
  analyze_observations
}

trap on_usr1 USR1

# ─────────────────────────────────────────────
# Main loop
# ─────────────────────────────────────────────

echo $$ > "$PID_FILE"
log "Observer started (PID $$, project: ${PROJECT_NAME})"
log "  LEARNING_DIR: ${LEARNING_DIR}"
log "  OBSERVATIONS_FILE: ${OBSERVATIONS_FILE}"
log "  INSTINCTS_DIR: ${INSTINCTS_DIR}"
log "  SLEEP_INTERVAL: ${SLEEP_INTERVAL}s"
log "  MIN_OBSERVATIONS: ${MIN_OBSERVATIONS}"

# Initial prune
prune_instincts

while true; do
  sleep "$SLEEP_INTERVAL" &
  wait $! 2>/dev/null

  analyze_observations
done
