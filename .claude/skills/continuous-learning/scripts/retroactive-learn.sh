#!/usr/bin/env bash
# Continuous Learning - Retroactive Session Analyzer
#
# Processes historical Claude Code session JSONL files through:
#   1. extract-session.py — extracts high-signal content into chunks
#   2. claude --model haiku — analyzes each chunk for patterns
#   3. Generates instinct files in .claude/learning/instincts/personal/
#
# Usage:
#   retroactive-learn.sh --sessions "file1.jsonl,file2.jsonl"
#   retroactive-learn.sh --sessions-dir /path/to/sessions
#   retroactive-learn.sh --dry-run --sessions-dir /path/to/sessions

set +e
unset CLAUDECODE

# ─────────────────────────────────────────────
# Resolve project paths
# ─────────────────────────────────────────────

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=resolve-root.sh
source "${SCRIPT_DIR}/resolve-root.sh"

_clv2_ensure_dirs

# ─────────────────────────────────────────────
# Path variables
# ─────────────────────────────────────────────

LOG_FILE="${LEARNING_DIR}/retroactive.log"
INSTINCTS_DIR="${INSTINCTS_DIR:-${LEARNING_DIR}/instincts/personal}"
MANIFEST_FILE="${LEARNING_DIR}/retroactive-manifest.json"
ANALYZER_PROMPT="${SKILL_ROOT}/agents/retroactive-analyzer.md"
EXTRACT_SCRIPT="${SCRIPT_DIR}/extract-session.py"
PROJECT_NAME="${PROJECT_NAME:-$(basename "$GIT_ROOT")}"

# ─────────────────────────────────────────────
# Tunables
# ─────────────────────────────────────────────

WATCHDOG_TIMEOUT="${CLV2_WATCHDOG_TIMEOUT:-180}"
CHUNK_COOLDOWN=2
SESSION_COOLDOWN=2
MIN_USER_MESSAGES="${CLV2_MIN_USER_MESSAGES:-3}"
MAX_EXTRACT_CHARS="${CLV2_MAX_EXTRACT_CHARS:-30000}"

# ─────────────────────────────────────────────
# Argument parsing
# ─────────────────────────────────────────────

SESSIONS=""
SESSIONS_DIR=""
DRY_RUN=0
FORCE=0
VERBOSE=0

while [ $# -gt 0 ]; do
  case "$1" in
    --sessions)     SESSIONS="$2"; shift 2 ;;
    --sessions-dir) SESSIONS_DIR="$2"; shift 2 ;;
    --dry-run)      DRY_RUN=1; shift ;;
    --force)        FORCE=1; shift ;;
    --verbose)      VERBOSE=1; shift ;;
    *)              echo "Unknown argument: $1" >&2; exit 1 ;;
  esac
done

# ─────────────────────────────────────────────
# Logging
# ─────────────────────────────────────────────

log() {
  echo "[$(date '+%Y-%m-%d %H:%M:%S')] $*" >> "$LOG_FILE"
  if [ "$VERBOSE" -eq 1 ]; then
    echo "$*" >&2
  fi
}

# ─────────────────────────────────────────────
# Manifest helpers
# ─────────────────────────────────────────────

load_manifest() {
  if [ -f "$MANIFEST_FILE" ]; then
    cat "$MANIFEST_FILE"
  else
    echo '{"version":1,"processed":{}}'
  fi
}

is_processed() {
  local session_name="$1"
  local manifest="$2"
  if [ "$FORCE" -eq 1 ]; then
    return 1
  fi
  echo "$manifest" | "$PYTHON_CMD" -c "
import json, sys
m = json.load(sys.stdin)
sys.exit(0 if '$session_name' in m.get('processed', {}) else 1)
" 2>/dev/null
}

update_manifest() {
  local session_name="$1"
  local line_count="$2"
  local instincts_before="$3"
  local instincts_after="$4"
  local chunks_processed="$5"

  local generated=$((instincts_after - instincts_before))

  "$PYTHON_CMD" -c "
import json, sys
from datetime import datetime, timezone

manifest_path = '$MANIFEST_FILE'
try:
    with open(manifest_path) as f:
        m = json.load(f)
except (FileNotFoundError, json.JSONDecodeError):
    m = {'version': 1, 'processed': {}}

m['processed']['$session_name'] = {
    'processed_at': datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'),
    'line_count': $line_count,
    'chunks_processed': $chunks_processed,
    'instincts_generated': $generated,
}

with open(manifest_path, 'w') as f:
    json.dump(m, f, indent=2)
" 2>/dev/null
}

count_instincts() {
  find "$INSTINCTS_DIR" -name "*.md" -type f 2>/dev/null | wc -l | tr -d ' '
}

# ─────────────────────────────────────────────
# Build session file list
# ─────────────────────────────────────────────

SESSION_FILES=()

if [ -n "$SESSIONS" ]; then
  IFS=',' read -ra SESSION_FILES <<< "$SESSIONS"
elif [ -n "$SESSIONS_DIR" ]; then
  while IFS= read -r f; do
    SESSION_FILES+=("$f")
  done < <(find "$SESSIONS_DIR" -name "*.jsonl" -type f 2>/dev/null | sort)
else
  echo "ERROR: Provide --sessions or --sessions-dir" >&2
  exit 1
fi

if [ ${#SESSION_FILES[@]} -eq 0 ]; then
  echo "No session files found."
  exit 0
fi

# ─────────────────────────────────────────────
# Filter already-processed sessions
# ─────────────────────────────────────────────

MANIFEST=$(load_manifest)
FILTERED_FILES=()

for f in "${SESSION_FILES[@]}"; do
  session_name="$(basename "$f")"
  if is_processed "$session_name" "$MANIFEST"; then
    if [ "$VERBOSE" -eq 1 ]; then
      echo "  SKIP (already processed): $session_name" >&2
    fi
  else
    FILTERED_FILES+=("$f")
  fi
done

if [ ${#FILTERED_FILES[@]} -eq 0 ]; then
  echo "All sessions already processed. Use --force to re-process."
  exit 0
fi

echo "Found ${#FILTERED_FILES[@]} session(s) to process."

# ─────────────────────────────────────────────
# Dry-run mode
# ─────────────────────────────────────────────

if [ "$DRY_RUN" -eq 1 ]; then
  echo ""
  echo "DRY RUN — would process:"
  for f in "${FILTERED_FILES[@]}"; do
    local_lines=$(wc -l < "$f" 2>/dev/null | tr -d ' ')
    echo "  $(basename "$f") ($local_lines lines)"
  done
  exit 0
fi

# ─────────────────────────────────────────────
# Read analyzer prompt template
# ─────────────────────────────────────────────

if [ ! -f "$ANALYZER_PROMPT" ]; then
  echo "ERROR: Analyzer prompt not found: $ANALYZER_PROMPT" >&2
  exit 1
fi

PROMPT_TEMPLATE=$(cat "$ANALYZER_PROMPT")

# ─────────────────────────────────────────────
# Process sessions
# ─────────────────────────────────────────────

TOTAL_SESSIONS=${#FILTERED_FILES[@]}
TOTAL_INSTINCTS_GENERATED=0
SESSION_NUM=0

log "Retroactive learning started: $TOTAL_SESSIONS session(s)"

for session_file in "${FILTERED_FILES[@]}"; do
  SESSION_NUM=$((SESSION_NUM + 1))
  session_name="$(basename "$session_file")"
  line_count=$(wc -l < "$session_file" 2>/dev/null | tr -d ' ')

  echo "[$SESSION_NUM/$TOTAL_SESSIONS] Processing $session_name ($line_count lines)..."
  log "Processing $session_name ($line_count lines)"

  # Extract session content into chunks
  chunks_file=$(mktemp "${LEARNING_DIR}/.retro-chunks.XXXXXX")
  "$PYTHON_CMD" "$EXTRACT_SCRIPT" "$session_file" --max-chars "$MAX_EXTRACT_CHARS" > "$chunks_file" 2>/dev/null

  if [ ! -s "$chunks_file" ]; then
    log "  No content extracted from $session_name"
    echo "  Skipped (no extractable content)"
    rm -f "$chunks_file"
    update_manifest "$session_name" "$line_count" 0 0 0
    continue
  fi

  # Check minimum user messages (from first chunk)
  user_msg_count=$(head -1 "$chunks_file" | "$PYTHON_CMD" -c "
import json, sys
d = json.load(sys.stdin)
print(d.get('user_message_count', 0))
" 2>/dev/null)

  if [ "${user_msg_count:-0}" -lt "$MIN_USER_MESSAGES" ]; then
    log "  Too few user messages ($user_msg_count < $MIN_USER_MESSAGES) in $session_name"
    echo "  Skipped (only $user_msg_count user messages)"
    rm -f "$chunks_file"
    update_manifest "$session_name" "$line_count" 0 0 0
    continue
  fi

  instincts_before=$(count_instincts)
  chunk_num=0
  total_chunks=$(wc -l < "$chunks_file" | tr -d ' ')

  # Process each chunk
  while IFS= read -r chunk_json; do
    chunk_num=$((chunk_num + 1))
    [ -z "$chunk_json" ] && continue

    log "  Chunk $chunk_num/$total_chunks"
    if [ "$total_chunks" -gt 1 ]; then
      echo "  Analyzing chunk $chunk_num/$total_chunks..."
    fi

    # Build prompt
    prompt_file=$(mktemp "${LEARNING_DIR}/.retro-prompt.XXXXXX")

    # Replace template variables
    prompt_text="${PROMPT_TEMPLATE//\{instincts_dir\}/$INSTINCTS_DIR}"
    prompt_text="${prompt_text//\{session_file\}/$session_name}"

    cat > "$prompt_file" <<PROMPT
${prompt_text}

--- BEGIN SESSION SUMMARY (chunk ${chunk_num}/${total_chunks}) ---
${chunk_json}
--- END SESSION SUMMARY ---
PROMPT

    # Run analysis with timeout (foreground, simpler than watchdog)
    timeout "$WATCHDOG_TIMEOUT" bash -c "
      ECC_SKIP_OBSERVE=1 ECC_HOOK_PROFILE=minimal \
        claude --model haiku --max-turns 10 --print \
        --permission-mode bypassPermissions \
        --allowedTools 'Read,Write' \
        < '$prompt_file' >> '$LOG_FILE' 2>&1
    "
    exit_code=$?

    rm -f "$prompt_file"

    if [ "$exit_code" -eq 0 ]; then
      log "  Chunk $chunk_num analysis completed"
    elif [ "$exit_code" -eq 124 ]; then
      log "  Chunk $chunk_num analysis timed out (${WATCHDOG_TIMEOUT}s) — results may still be valid"
    else
      log "  Chunk $chunk_num analysis exited with code $exit_code"
    fi

    # Cooldown between chunks
    if [ "$chunk_num" -lt "$total_chunks" ]; then
      sleep "$CHUNK_COOLDOWN"
    fi
  done < "$chunks_file"

  rm -f "$chunks_file"

  instincts_after=$(count_instincts)
  generated=$((instincts_after - instincts_before))
  TOTAL_INSTINCTS_GENERATED=$((TOTAL_INSTINCTS_GENERATED + generated))

  update_manifest "$session_name" "$line_count" "$instincts_before" "$instincts_after" "$chunk_num"

  if [ "$generated" -gt 0 ]; then
    echo "  Generated $generated instinct(s)"
  else
    echo "  No new instincts"
  fi

  log "  Session complete: $generated instinct(s) from $chunk_num chunk(s)"

  # Cooldown between sessions
  if [ "$SESSION_NUM" -lt "$TOTAL_SESSIONS" ]; then
    sleep "$SESSION_COOLDOWN"
  fi
done

echo ""
echo "Retroactive learning complete: $TOTAL_SESSIONS session(s), $TOTAL_INSTINCTS_GENERATED instinct(s) generated."
log "Retroactive learning complete: $TOTAL_SESSIONS session(s), $TOTAL_INSTINCTS_GENERATED instinct(s)"
