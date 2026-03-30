#!/bin/bash
# Continuous Learning - Observer Lifecycle Manager (project-scoped)
#
# Starts, stops, or queries the background observer loop that
# periodically analyzes tool-use observations and generates instincts.
#
# Usage:
#   start-observer.sh start [--reset]
#   start-observer.sh stop
#   start-observer.sh status

set -e

# ─────────────────────────────────────────────
# Resolve paths
# ─────────────────────────────────────────────

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SKILL_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

# shellcheck source=../scripts/resolve-root.sh
source "${SKILL_ROOT}/scripts/resolve-root.sh"

# ─────────────────────────────────────────────
# Path variables (all under LEARNING_DIR)
# ─────────────────────────────────────────────

CONFIG_FILE="${SKILL_ROOT}/config.json"
PID_FILE="${LEARNING_DIR}/.observer.pid"
LOG_FILE="${LEARNING_DIR}/observer.log"
OBSERVATIONS_FILE="${LEARNING_DIR}/observations.jsonl"
INSTINCTS_DIR="${LEARNING_DIR}/instincts/personal"
SENTINEL_FILE="${GIT_ROOT}/.observer.lock"
PROJECT_NAME="$(basename "$GIT_ROOT")"
OBSERVER_LOOP_SCRIPT="${SCRIPT_DIR}/observer-loop.sh"

# ─────────────────────────────────────────────
# Read config from config.json
# ─────────────────────────────────────────────

_read_config() {
  local key="$1"
  local default="$2"
  if [ -z "$PYTHON_CMD" ] || [ ! -f "$CONFIG_FILE" ]; then
    echo "$default"
    return
  fi
  CLV2_CFG_FILE="$CONFIG_FILE" CLV2_CFG_KEY="$key" CLV2_CFG_DEFAULT="$default" \
    "$PYTHON_CMD" -c '
import json, os
try:
    with open(os.environ["CLV2_CFG_FILE"]) as f:
        cfg = json.load(f)
    val = cfg
    for k in os.environ["CLV2_CFG_KEY"].split("."):
        val = val[k]
    print(val)
except Exception:
    print(os.environ["CLV2_CFG_DEFAULT"])
' 2>/dev/null || echo "$default"
}

OBSERVER_ENABLED=$(_read_config "observer.enabled" "false")
OBSERVER_INTERVAL_MINUTES=$(_read_config "observer.run_interval_minutes" "5")
MIN_OBSERVATIONS=$(_read_config "observer.min_observations_to_analyze" "20")
OBSERVER_INTERVAL_SECONDS=$((OBSERVER_INTERVAL_MINUTES * 60))

# ─────────────────────────────────────────────
# Windows / Git-Bash detection
# ─────────────────────────────────────────────

CLV2_IS_WINDOWS="false"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*)
    CLV2_IS_WINDOWS="true"
    ;;
esac

# Prompt pattern guard — detects if the observer-loop gets stuck
# waiting for interactive input (should never happen in background)
CLV2_OBSERVER_PROMPT_PATTERN='(Do you want|Are you sure|Continue\?|Press any key|Enter .*:|\[y/N\]|\[Y/n\])'

# ─────────────────────────────────────────────
# Guard sentinel
# ─────────────────────────────────────────────

write_guard_sentinel() {
  cat > "$SENTINEL_FILE" <<SENTINEL
# Continuous Learning Observer Lock
# This file indicates the observer is running.
# PID: $(cat "$PID_FILE" 2>/dev/null || echo "unknown")
# Started: $(date -u +"%Y-%m-%dT%H:%M:%SZ")
# Project: ${PROJECT_NAME}
SENTINEL
}

# ─────────────────────────────────────────────
# Stop observer if running
# ─────────────────────────────────────────────

stop_observer_if_running() {
  if [ -f "$PID_FILE" ]; then
    local pid
    pid=$(cat "$PID_FILE" 2>/dev/null || true)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      echo "[observer] Stopping observer (PID ${pid})..."
      kill "$pid" 2>/dev/null || true
      # Wait briefly for graceful shutdown
      local i=0
      while [ $i -lt 10 ] && kill -0 "$pid" 2>/dev/null; do
        sleep 0.5
        i=$((i + 1))
      done
      # Force kill if still alive
      if kill -0 "$pid" 2>/dev/null; then
        kill -9 "$pid" 2>/dev/null || true
      fi
      echo "[observer] Stopped."
    fi
    rm -f "$PID_FILE"
  fi
  rm -f "$SENTINEL_FILE"
}

# ─────────────────────────────────────────────
# CLI actions
# ─────────────────────────────────────────────

ACTION="${1:-}"
RESET_FLAG=""
shift || true
for arg in "$@"; do
  case "$arg" in
    --reset) RESET_FLAG="true" ;;
  esac
done

case "$ACTION" in

  # ── STOP ──────────────────────────────────
  stop)
    stop_observer_if_running
    echo "[observer] Observer stopped for project: ${PROJECT_NAME}"
    ;;

  # ── STATUS ────────────────────────────────
  status)
    echo "Project: ${PROJECT_NAME}"
    echo "Storage: ${LEARNING_DIR}"
    echo "Config:  ${CONFIG_FILE}"
    echo "Enabled: ${OBSERVER_ENABLED}"
    echo ""

    if [ -f "$PID_FILE" ]; then
      pid=$(cat "$PID_FILE" 2>/dev/null || true)
      if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
        echo "Observer: RUNNING (PID ${pid})"
      else
        echo "Observer: STALE PID file (process not running)"
      fi
    else
      echo "Observer: NOT RUNNING"
    fi

    echo "Log:     ${LOG_FILE}"

    if [ -f "$OBSERVATIONS_FILE" ]; then
      obs_count=$(wc -l < "$OBSERVATIONS_FILE" | tr -d ' ')
      echo "Observations: ${obs_count}"
    else
      echo "Observations: 0"
    fi

    if [ -d "$INSTINCTS_DIR" ]; then
      instinct_count=$(find "$INSTINCTS_DIR" -type f -name '*.md' 2>/dev/null | wc -l | tr -d ' ')
      echo "Instincts: ${instinct_count}"
    else
      echo "Instincts: 0"
    fi
    ;;

  # ── START ─────────────────────────────────
  start)
    # Handle --reset flag
    if [ "$RESET_FLAG" = "true" ]; then
      echo "[observer] Resetting observations..."
      stop_observer_if_running
      rm -f "$OBSERVATIONS_FILE"
      echo "[observer] Observations cleared."
    fi

    # Check if enabled
    if [ "$OBSERVER_ENABLED" != "True" ] && [ "$OBSERVER_ENABLED" != "true" ]; then
      echo "[observer] Observer is disabled in config. Set observer.enabled=true in ${CONFIG_FILE}"
      exit 1
    fi

    # Check if already running
    if [ -f "$PID_FILE" ]; then
      existing_pid=$(cat "$PID_FILE" 2>/dev/null || true)
      if [ -n "$existing_pid" ] && kill -0 "$existing_pid" 2>/dev/null; then
        echo "[observer] Already running (PID ${existing_pid})"
        exit 0
      fi
      # Stale PID file
      rm -f "$PID_FILE"
    fi

    # Check observer-loop script exists
    if [ ! -f "$OBSERVER_LOOP_SCRIPT" ]; then
      echo "[observer] ERROR: observer-loop.sh not found at ${OBSERVER_LOOP_SCRIPT}" >&2
      exit 1
    fi

    # Ensure directories exist
    mkdir -p "$INSTINCTS_DIR"
    mkdir -p "$(dirname "$LOG_FILE")"

    echo "[observer] Starting observer..."
    echo "Project: ${PROJECT_NAME}"
    echo "Storage: ${LEARNING_DIR}"
    echo "Interval: ${OBSERVER_INTERVAL_MINUTES}m (${OBSERVER_INTERVAL_SECONDS}s)"
    echo "Min observations: ${MIN_OBSERVATIONS}"

    # Launch observer-loop in background via nohup
    nohup env \
      LEARNING_DIR="$LEARNING_DIR" \
      PID_FILE="$PID_FILE" \
      LOG_FILE="$LOG_FILE" \
      OBSERVATIONS_FILE="$OBSERVATIONS_FILE" \
      INSTINCTS_DIR="$INSTINCTS_DIR" \
      PROJECT_NAME="$PROJECT_NAME" \
      MIN_OBSERVATIONS="$MIN_OBSERVATIONS" \
      OBSERVER_INTERVAL_SECONDS="$OBSERVER_INTERVAL_SECONDS" \
      CLV2_IS_WINDOWS="$CLV2_IS_WINDOWS" \
      CLV2_OBSERVER_PROMPT_PATTERN="$CLV2_OBSERVER_PROMPT_PATTERN" \
      bash "$OBSERVER_LOOP_SCRIPT" \
      >> "$LOG_FILE" 2>&1 &

    LOOP_PID=$!
    echo "$LOOP_PID" > "$PID_FILE"
    write_guard_sentinel

    # Wait briefly and verify it started
    sleep 1

    if ! kill -0 "$LOOP_PID" 2>/dev/null; then
      echo "[observer] ERROR: Observer failed to start. Check log: ${LOG_FILE}" >&2
      rm -f "$PID_FILE" "$SENTINEL_FILE"
      # Show last few lines of log for diagnostics
      if [ -f "$LOG_FILE" ]; then
        echo "--- Last 10 lines of log ---"
        tail -10 "$LOG_FILE" 2>/dev/null || true
      fi
      exit 1
    fi

    # Check for confirmation-seeking output (prompt pattern guard)
    if [ -f "$LOG_FILE" ]; then
      recent_output=$(tail -5 "$LOG_FILE" 2>/dev/null || true)
      if echo "$recent_output" | grep -qEi "$CLV2_OBSERVER_PROMPT_PATTERN"; then
        echo "[observer] ERROR: Observer appears to be waiting for interactive input. Killing." >&2
        stop_observer_if_running
        exit 1
      fi
    fi

    echo "[observer] Running (PID ${LOOP_PID})"
    ;;

  # ── USAGE ─────────────────────────────────
  *)
    echo "Usage: $(basename "$0") {start|stop|status} [--reset]"
    echo ""
    echo "  start   Start the background observer loop"
    echo "  stop    Stop the observer"
    echo "  status  Show observer status and statistics"
    echo ""
    echo "  --reset Clear observations before starting (use with start)"
    exit 1
    ;;
esac
