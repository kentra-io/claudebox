# Continuous Learning for Claude Code

Project-scoped system that transforms Claude Code sessions into reusable
knowledge through "instincts" -- small learned behaviors with confidence
scoring that evolve over time.

## How It Works

1. **PreToolUse/PostToolUse hooks** capture every tool call to
   `<git-root>/.claude/learning/observations.jsonl` (secrets scrubbed).
2. A **background observer** (Haiku-powered) periodically analyzes
   observations for recurring patterns.
3. Detected patterns become **instincts** stored in
   `<git-root>/.claude/learning/instincts/personal/`.
4. Instinct confidence scores (0.3--0.85) increase with repeated observations.

All data is project-scoped under `<git-root>/.claude/learning/`. No global
paths. Works correctly from git worktrees.

## Components

| File | Purpose |
|------|---------|
| `hooks/observe.sh` | Captures tool events with secret scrubbing |
| `agents/observer-loop.sh` | Background analysis daemon |
| `agents/session-guardian.sh` | Gates analysis (active hours, cooldown, idle) |
| `agents/start-observer.sh` | Start/stop/status lifecycle manager |
| `scripts/instinct-cli.py` | CLI for status, import, export, evolve, prune, retroactive |
| `scripts/extract-session.py` | Session JSONL extraction and chunking |
| `scripts/retroactive-learn.sh` | Retroactive analysis pipeline |
| `agents/retroactive-analyzer.md` | Haiku prompt for session-level analysis |
| `scripts/resolve-root.sh` | Git root resolution (worktree-safe) |

## Enabling

1. Set `observer.enabled: true` in `config.json`.
2. Hook wiring lives in `.claude/settings.local.json` (PreToolUse/PostToolUse).
3. Start the observer:
   ```bash
   bash .claude/skills/continuous-learning/agents/start-observer.sh start
   ```

## CLI Commands

```
instinct-cli.py status          Show learned instincts
instinct-cli.py prune           Remove stale pending instincts
instinct-cli.py evolve          Cluster instincts into skills/commands/agents
instinct-cli.py import <file>   Import instincts from file
instinct-cli.py export          Export instincts
instinct-cli.py retroactive     Learn from historical session files
```

## Retroactive Learning

Process historical session files (`.claude/sessions/*.jsonl`) to extract
patterns and generate instincts from past conversations.

```bash
instinct-cli.py retroactive                  # Process up to 10 unprocessed sessions
instinct-cli.py retroactive --batch-size 20  # Process more sessions at once
instinct-cli.py retroactive --session X      # Process a specific session file
instinct-cli.py retroactive --dry-run        # Preview what would be processed
instinct-cli.py retroactive --force          # Re-process already-processed sessions
```

The pipeline:
1. `extract-session.py` reads session JSONL and extracts user messages,
   corrections, errors, and tool sequences into compressed chunks
2. Each chunk is analyzed by Haiku for behavioral patterns
3. Detected patterns become instincts with `source: "retroactive-session"`

A manifest at `.claude/learning/retroactive-manifest.json` tracks which
sessions have been processed to avoid duplicate work.

## When to Use

Activate this skill in any project where you want Claude Code to accumulate
project-specific patterns -- coding conventions, common fixes, preferred
tools -- and have them surface automatically in future sessions.
