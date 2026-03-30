#!/bin/bash
# Continuous Learning - Observation Hook (Project-Scoped)
#
# Captures tool use events for pattern analysis.
# Claude Code passes hook data via stdin as JSON.
#
# All observations are stored under <git-root>/.claude/learning/.
# No global (~/.claude) paths are used.
#
# Register in .claude/settings.local.json:
#   PreToolUse/PostToolUse → this script

set -e

# Hook phase from CLI argument: "pre" (PreToolUse) or "post" (PostToolUse)
HOOK_PHASE="${1:-post}"

# Read JSON from stdin (Claude Code hook format)
INPUT_JSON=$(cat)

if [ -z "$INPUT_JSON" ]; then
  exit 0
fi

# ─────────────────────────────────────────────
# Resolve project root and python
# ─────────────────────────────────────────────

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SKILL_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

# Source resolve-root.sh — sets GIT_ROOT, LEARNING_DIR, PYTHON_CMD
source "${SKILL_ROOT}/scripts/resolve-root.sh"

if [ -z "$PYTHON_CMD" ]; then
  echo "[observe] No python interpreter found, skipping observation" >&2
  exit 0
fi

# ─────────────────────────────────────────────
# Session guards (prevent self-observation loops)
# ─────────────────────────────────────────────

# Skip if disabled
if [ -f "${LEARNING_DIR}/disabled" ]; then
  exit 0
fi

# Only interactive CLI sessions
case "${CLAUDE_CODE_ENTRYPOINT:-cli}" in
  cli|sdk-ts) ;;
  *) exit 0 ;;
esac

# Minimal hook profile suppresses non-essential hooks
[ "${ECC_HOOK_PROFILE:-standard}" = "minimal" ] && exit 0

# Cooperative skip for automated sessions
[ "${ECC_SKIP_OBSERVE:-0}" = "1" ] && exit 0

# Subagent sessions are automated
_AGENT_ID=$(echo "$INPUT_JSON" | "$PYTHON_CMD" -c "import json,sys; print(json.load(sys.stdin).get('agent_id',''))" 2>/dev/null || true)
[ -n "$_AGENT_ID" ] && exit 0

# Skip known observer-session paths
_SKIP_PATHS="${ECC_OBSERVE_SKIP_PATHS:-observer-sessions,.claude-mem}"
STDIN_CWD=$(echo "$INPUT_JSON" | "$PYTHON_CMD" -c '
import json, sys
try:
    data = json.load(sys.stdin)
    print(data.get("cwd", ""))
except (KeyError, TypeError, ValueError):
    print("")
' 2>/dev/null || echo "")

if [ -n "$STDIN_CWD" ]; then
  IFS=',' read -ra _SKIP_ARRAY <<< "$_SKIP_PATHS"
  for _pattern in "${_SKIP_ARRAY[@]}"; do
    _pattern="${_pattern#"${_pattern%%[![:space:]]*}"}"
    _pattern="${_pattern%"${_pattern##*[![:space:]]}"}"
    [ -z "$_pattern" ] && continue
    case "$STDIN_CWD" in *"$_pattern"*) exit 0 ;; esac
  done
fi

# ─────────────────────────────────────────────
# Ensure directories exist
# ─────────────────────────────────────────────

_clv2_ensure_dirs

# ─────────────────────────────────────────────
# Configuration
# ─────────────────────────────────────────────

OBSERVATIONS_FILE="${LEARNING_DIR}/observations.jsonl"
MAX_FILE_SIZE_MB=10

# Auto-purge archived observations older than 30 days (once per day)
PURGE_MARKER="${LEARNING_DIR}/.last-purge"
if [ ! -f "$PURGE_MARKER" ] || [ "$(find "$PURGE_MARKER" -mtime +1 2>/dev/null)" ]; then
  find "${LEARNING_DIR}" -name "observations-*.jsonl" -mtime +30 -delete 2>/dev/null || true
  touch "$PURGE_MARKER" 2>/dev/null || true
fi

# ─────────────────────────────────────────────
# Parse hook input
# ─────────────────────────────────────────────

PARSED=$(echo "$INPUT_JSON" | HOOK_PHASE="$HOOK_PHASE" "$PYTHON_CMD" -c '
import json, sys, os

try:
    data = json.load(sys.stdin)
    hook_phase = os.environ.get("HOOK_PHASE", "post")
    event = "tool_start" if hook_phase == "pre" else "tool_complete"

    tool_name = data.get("tool_name", data.get("tool", "unknown"))
    tool_input = data.get("tool_input", data.get("input", {}))
    tool_output = data.get("tool_response")
    if tool_output is None:
        tool_output = data.get("tool_output", data.get("output", ""))
    session_id = data.get("session_id", "unknown")
    tool_use_id = data.get("tool_use_id", "")
    cwd = data.get("cwd", "")

    if isinstance(tool_input, dict):
        tool_input_str = json.dumps(tool_input)[:5000]
    else:
        tool_input_str = str(tool_input)[:5000]

    if isinstance(tool_output, dict):
        tool_response_str = json.dumps(tool_output)[:5000]
    else:
        tool_response_str = str(tool_output)[:5000]

    print(json.dumps({
        "parsed": True,
        "event": event,
        "tool": tool_name,
        "input": tool_input_str if event == "tool_start" else None,
        "output": tool_response_str if event == "tool_complete" else None,
        "session": session_id,
        "tool_use_id": tool_use_id,
        "cwd": cwd
    }))
except Exception as e:
    print(json.dumps({"parsed": False, "error": str(e)}))
')

PARSED_OK=$(echo "$PARSED" | "$PYTHON_CMD" -c "import json,sys; print(json.load(sys.stdin).get('parsed', False))" 2>/dev/null || echo "False")

if [ "$PARSED_OK" != "True" ]; then
  timestamp=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
  export TIMESTAMP="$timestamp"
  echo "$INPUT_JSON" | "$PYTHON_CMD" -c '
import json, sys, os, re

_SECRET_RE = re.compile(
    r"(?i)(api[_-]?key|token|secret|password|authorization|credentials?|auth)"
    r"""(["'"'"'"'"'"'\s:=]+)"""
    r"([A-Za-z]+\s+)?"
    r"([A-Za-z0-9_\-/.+=]{8,})"
)

raw = sys.stdin.read()[:2000]
raw = _SECRET_RE.sub(lambda m: m.group(1) + m.group(2) + (m.group(3) or "") + "[REDACTED]", raw)
print(json.dumps({"timestamp": os.environ["TIMESTAMP"], "event": "parse_error", "raw": raw}))
' >> "$OBSERVATIONS_FILE"
  exit 0
fi

# ─────────────────────────────────────────────
# Archive if file too large
# ─────────────────────────────────────────────

if [ -f "$OBSERVATIONS_FILE" ]; then
  file_size_mb=$(du -m "$OBSERVATIONS_FILE" 2>/dev/null | cut -f1)
  if [ "${file_size_mb:-0}" -ge "$MAX_FILE_SIZE_MB" ]; then
    archive_dir="${LEARNING_DIR}/observations.archive"
    mkdir -p "$archive_dir"
    mv "$OBSERVATIONS_FILE" "$archive_dir/observations-$(date +%Y%m%d-%H%M%S)-$$.jsonl" 2>/dev/null || true
  fi
fi

# ─────────────────────────────────────────────
# Write observation (with secret scrubbing)
# ─────────────────────────────────────────────

timestamp=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
export TIMESTAMP="$timestamp"

echo "$PARSED" | "$PYTHON_CMD" -c '
import json, sys, os, re

parsed = json.load(sys.stdin)
observation = {
    "timestamp": os.environ["TIMESTAMP"],
    "event": parsed["event"],
    "tool": parsed["tool"],
    "session": parsed["session"]
}

_SECRET_RE = re.compile(
    r"(?i)(api[_-]?key|token|secret|password|authorization|credentials?|auth)"
    r"""(["'"'"'"'"'"'\s:=]+)"""
    r"([A-Za-z]+\s+)?"
    r"([A-Za-z0-9_\-/.+=]{8,})"
)

def scrub(val):
    if val is None:
        return None
    return _SECRET_RE.sub(lambda m: m.group(1) + m.group(2) + (m.group(3) or "") + "[REDACTED]", str(val))

if parsed["input"]:
    observation["input"] = scrub(parsed["input"])
if parsed["output"] is not None:
    observation["output"] = scrub(parsed["output"])

print(json.dumps(observation))
' >> "$OBSERVATIONS_FILE"

# ─────────────────────────────────────────────
# Signal observer if running (throttled)
# ─────────────────────────────────────────────

SIGNAL_EVERY_N="${ECC_OBSERVER_SIGNAL_EVERY_N:-20}"
SIGNAL_COUNTER_FILE="${LEARNING_DIR}/.observer-signal-counter"

should_signal=0
if [ -f "$SIGNAL_COUNTER_FILE" ]; then
  counter=$(cat "$SIGNAL_COUNTER_FILE" 2>/dev/null || echo 0)
  counter=$((counter + 1))
  if [ "$counter" -ge "$SIGNAL_EVERY_N" ]; then
    should_signal=1
    counter=0
  fi
  echo "$counter" > "$SIGNAL_COUNTER_FILE"
else
  echo "1" > "$SIGNAL_COUNTER_FILE"
fi

if [ "$should_signal" -eq 1 ]; then
  PID_FILE="${LEARNING_DIR}/.observer.pid"
  if [ -f "$PID_FILE" ]; then
    observer_pid=$(cat "$PID_FILE" 2>/dev/null || true)
    case "$observer_pid" in
      ''|*[!0-9]*|0|1) rm -f "$PID_FILE" 2>/dev/null || true ;;
      *)
        if kill -0 "$observer_pid" 2>/dev/null; then
          kill -USR1 "$observer_pid" 2>/dev/null || true
        else
          rm -f "$PID_FILE" 2>/dev/null || true
        fi
        ;;
    esac
  fi
fi

# ─────────────────────────────────────────────
# Lazy-start observer if enabled but not running
# ─────────────────────────────────────────────

OBSERVER_ENABLED=false
CONFIG_FILE="${LEARNING_DIR}/config.json"
if [ -f "$CONFIG_FILE" ] && [ -n "$PYTHON_CMD" ]; then
  _enabled=$(CLV2_CONFIG_PATH="$CONFIG_FILE" "$PYTHON_CMD" -c "
import json, os
with open(os.environ['CLV2_CONFIG_PATH']) as f:
    cfg = json.load(f)
print(str(cfg.get('observer', {}).get('enabled', False)).lower())
" 2>/dev/null || echo "false")
  if [ "$_enabled" = "true" ]; then
    OBSERVER_ENABLED=true
  fi
fi

if [ "$OBSERVER_ENABLED" = "true" ]; then
  PID_FILE="${LEARNING_DIR}/.observer.pid"
  # Check if observer is running
  if [ -f "$PID_FILE" ]; then
    pid=$(cat "$PID_FILE" 2>/dev/null || true)
    case "$pid" in
      ''|*[!0-9]*|0|1) rm -f "$PID_FILE" 2>/dev/null || true ;;
      *)
        if kill -0 "$pid" 2>/dev/null; then
          exit 0  # Already running
        fi
        rm -f "$PID_FILE" 2>/dev/null || true
        ;;
    esac
  fi

  # Start observer in background
  LAZY_START_LOCK="${LEARNING_DIR}/.observer-start.lock"
  if command -v flock >/dev/null 2>&1; then
    (
      flock -n 9 || exit 0
      if [ ! -f "$PID_FILE" ]; then
        nohup "${SKILL_ROOT}/agents/start-observer.sh" start >/dev/null 2>&1 &
      fi
    ) 9>"$LAZY_START_LOCK"
  else
    # macOS fallback
    if [ ! -f "$PID_FILE" ]; then
      nohup "${SKILL_ROOT}/agents/start-observer.sh" start >/dev/null 2>&1 &
    fi
  fi
fi

exit 0
