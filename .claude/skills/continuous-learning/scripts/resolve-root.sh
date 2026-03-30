#!/bin/bash
# Continuous Learning - Project Root Resolution
#
# Finds the git root directory (not worktree root) and sets up
# learning storage paths. Sourced by other scripts.
#
# Exports:
#   GIT_ROOT     - Absolute path to the main git repository root
#   LEARNING_DIR - Path to .claude/learning/ under GIT_ROOT
#   SKILL_ROOT   - Path to .claude/skills/continuous-learning/

set -e

# Find the real git root (not worktree root)
# git rev-parse --git-common-dir returns <root>/.git even from worktrees
_CLV2_GIT_COMMON=$(git rev-parse --git-common-dir 2>/dev/null || true)

if [ -z "$_CLV2_GIT_COMMON" ]; then
  echo "[continuous-learning] Not in a git repository, skipping" >&2
  exit 0
fi

GIT_ROOT=$(cd "$(dirname "$_CLV2_GIT_COMMON")" && pwd)
LEARNING_DIR="${GIT_ROOT}/.claude/learning"
SKILL_ROOT="${GIT_ROOT}/.claude/skills/continuous-learning"

export GIT_ROOT LEARNING_DIR SKILL_ROOT

# Resolve python command
_clv2_resolve_python() {
  if [ -n "${CLV2_PYTHON_CMD:-}" ] && command -v "$CLV2_PYTHON_CMD" >/dev/null 2>&1; then
    printf '%s\n' "$CLV2_PYTHON_CMD"
    return 0
  fi
  for cmd in python3 python; do
    if command -v "$cmd" >/dev/null 2>&1; then
      printf '%s\n' "$cmd"
      return 0
    fi
  done
  return 1
}

PYTHON_CMD="$(_clv2_resolve_python 2>/dev/null || true)"
export PYTHON_CMD

# Ensure learning directory structure exists
_clv2_ensure_dirs() {
  mkdir -p "${LEARNING_DIR}/instincts/personal"
  mkdir -p "${LEARNING_DIR}/instincts/inherited"
  mkdir -p "${LEARNING_DIR}/observations.archive"
  mkdir -p "${LEARNING_DIR}/evolved/skills"
  mkdir -p "${LEARNING_DIR}/evolved/commands"
  mkdir -p "${LEARNING_DIR}/evolved/agents"
}
