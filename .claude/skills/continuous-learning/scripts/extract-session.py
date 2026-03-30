#!/usr/bin/env python3
"""
extract-session.py — Extract high-signal content from Claude Code session JSONL files.

Reads a session JSONL file, extracts user messages, assistant summaries,
corrections, errors, and tool sequences, then outputs one or more JSON
chunks to stdout (newline-delimited).

Large sessions are split into chunks so each stays under MAX_EXTRACT_CHARS.
Corrections and errors are duplicated in every chunk (high-signal context).

Usage:
    python3 extract-session.py <session_file> [--max-chars N]
"""

import json
import re
import sys
from pathlib import Path

# ---------------------------------------------------------------------------
# Defaults
# ---------------------------------------------------------------------------

DEFAULT_MAX_CHARS = 30_000

# ---------------------------------------------------------------------------
# Secret scrubbing (mirrors observe.sh pattern)
# ---------------------------------------------------------------------------

_SECRET_RE = re.compile(
    r"(?i)(api[_\-]?key|token|secret|password|authorization|credentials?|auth)"
    r"""(["'\s:=]+)"""
    r"([A-Za-z]+\s+)?"
    r"([A-Za-z0-9_\-/.+=]{8,})"
)


def scrub_secrets(text: str) -> str:
    return _SECRET_RE.sub(r"\1\2\3[REDACTED]", text)


# ---------------------------------------------------------------------------
# Correction detection
# ---------------------------------------------------------------------------

_CORRECTION_PATTERNS = [
    re.compile(r"(?i)^no[,.\s]"),
    re.compile(r"(?i)\bdon'?t\b"),
    re.compile(r"(?i)\bdo not\b"),
    re.compile(r"(?i)\binstead\b"),
    re.compile(r"(?i)^actually[,.\s]"),
    re.compile(r"(?i)\bwrong\b"),
    re.compile(r"(?i)\bnot what I\b"),
    re.compile(r"(?i)^stop\b"),
    re.compile(r"(?i)\bthat'?s not\b"),
    re.compile(r"(?i)\bI meant\b"),
    re.compile(r"(?i)\bI said\b"),
    re.compile(r"(?i)\bI want(?:ed)?\b"),
    re.compile(r"(?i)\bplease don'?t\b"),
]

_ERROR_PATTERNS = re.compile(
    r"(?i)(?:^ERROR[:\s]|^Exception[:\s]|^FAILED[:\s]|COMPILATION.FAILED"
    r"|Traceback \(most recent|stack.?trace:"
    r"|error\[\d+\]|BUILD FAILED|CompilationFailedException"
    r"|command not found|No such file or directory|Permission denied"
    r"|exit code [1-9]|exited with code [1-9]|non-zero exit)"
)


def is_correction(text: str) -> bool:
    return any(p.search(text) for p in _CORRECTION_PATTERNS)


def has_error(text: str) -> bool:
    """Detect actual errors, not file contents that happen to mention error-related words."""
    # Skip if content looks like a file read (line-numbered output)
    if re.match(r"^\s*\d+\s*→", text.strip()):
        return False
    # Skip if content looks like code/documentation (markdown headers, code blocks)
    if text.strip().startswith(("# ", "```", "## ", "---")):
        return False
    return bool(_ERROR_PATTERNS.search(text))


# ---------------------------------------------------------------------------
# Session extraction
# ---------------------------------------------------------------------------


def extract_session(file_path: str) -> dict:
    """Parse a session JSONL and return the full extracted data (before chunking)."""

    path = Path(file_path)
    lines = path.read_text(encoding="utf-8", errors="replace").strip().splitlines()

    metadata = {
        "session_file": path.name,
        "timestamp": "",
        "worktree": "",
    }
    user_messages: list[str] = []
    assistant_summaries: list[str] = []
    corrections: list[dict] = []
    errors: list[dict] = []
    tool_sequence: list[str] = []

    last_assistant_text = ""
    last_type = ""
    position = 0

    for raw_line in lines:
        raw_line = raw_line.strip()
        if not raw_line:
            continue

        try:
            obj = json.loads(raw_line)
        except json.JSONDecodeError:
            continue

        msg_type = obj.get("type", "")

        # Header line (no type, has worktree)
        if not msg_type and "worktree" in obj:
            metadata["worktree"] = obj.get("worktree", "")
            metadata["timestamp"] = obj.get("timestamp", "")
            continue

        # Skip non-conversation types
        if msg_type in ("progress", "file-history-snapshot"):
            continue

        # System messages — skip
        if msg_type == "system":
            continue

        message = obj.get("message", {})
        if not isinstance(message, dict):
            continue

        role = message.get("role", "")
        content = message.get("content", "")

        # --- User messages ---
        if msg_type == "user" and role == "user":
            position += 1

            # Plain text user message
            if isinstance(content, str) and content.strip():
                text = scrub_secrets(content.strip())

                # Strip XML-like system tags for cleaner extraction
                text = re.sub(r"<system-reminder>.*?</system-reminder>", "", text, flags=re.DOTALL).strip()
                text = re.sub(r"<[^>]+>", "", text).strip()

                if text:
                    user_messages.append(text)

                    # Correction detection — only for substantial user messages
                    if (last_type == "assistant"
                            and is_correction(text)
                            and len(text) > 5
                            and len(text) < 2000):
                        corrections.append({
                            "user_said": text[:500],
                            "context": last_assistant_text[:200],
                            "position": position,
                        })

            # Tool result content — check for errors
            if isinstance(content, list):
                for item in content:
                    if not isinstance(item, dict):
                        continue
                    if item.get("type") == "tool_result":
                        result_content = item.get("content", "")
                        if isinstance(result_content, str) and has_error(result_content):
                            # Find which tool this was for
                            tool_name = ""
                            tool_use_result = obj.get("toolUseResult", {})
                            if isinstance(tool_use_result, dict):
                                tool_name = tool_use_result.get("tool", "")
                            errors.append({
                                "tool": tool_name,
                                "error": scrub_secrets(result_content[:500]),
                                "position": position,
                            })

            last_type = "user"
            continue

        # --- Assistant messages ---
        if msg_type == "assistant" and role == "assistant":
            if isinstance(content, list):
                for item in content:
                    if not isinstance(item, dict):
                        continue

                    item_type = item.get("type", "")

                    if item_type == "text":
                        text = scrub_secrets(item.get("text", "").strip())
                        if text:
                            assistant_summaries.append(text[:500])
                            last_assistant_text = text[:200]

                    elif item_type == "tool_use":
                        tool_name = item.get("name", "")
                        if tool_name:
                            tool_sequence.append(tool_name)

            last_type = "assistant"
            continue

    unique_tools = sorted(set(tool_sequence))

    return {
        **metadata,
        "user_message_count": len(user_messages),
        "tool_use_count": len(tool_sequence),
        "user_messages": user_messages,
        "assistant_summaries": assistant_summaries,
        "corrections": corrections,
        "errors": errors,
        "tool_sequence": tool_sequence,
        "unique_tools": unique_tools,
    }


# ---------------------------------------------------------------------------
# Chunking
# ---------------------------------------------------------------------------


def estimate_chars(data: dict) -> int:
    return len(json.dumps(data, ensure_ascii=False))


def chunk_extraction(data: dict, max_chars: int) -> list[dict]:
    """Split extracted data into chunks that fit within max_chars."""

    # Base fields present in every chunk
    base = {
        "session_file": data["session_file"],
        "timestamp": data["timestamp"],
        "worktree": data["worktree"],
        "user_message_count": data["user_message_count"],
        "tool_use_count": data["tool_use_count"],
        "corrections": data["corrections"],
        "errors": data["errors"],
        "tool_sequence": data["tool_sequence"],
        "unique_tools": data["unique_tools"],
    }

    base_size = estimate_chars(base)

    # If everything fits in one chunk, return as-is
    full = {**base, "user_messages": data["user_messages"], "assistant_summaries": data["assistant_summaries"]}
    if estimate_chars(full) <= max_chars:
        full["chunk"] = 1
        full["total_chunks"] = 1
        return [full]

    # Need to split user_messages and assistant_summaries across chunks
    available = max_chars - base_size - 200  # overhead for chunk/total_chunks fields
    if available < 1000:
        available = 1000

    # Pair user messages with their corresponding assistant summaries
    user_msgs = data["user_messages"]
    asst_msgs = data["assistant_summaries"]

    chunks: list[dict] = []
    msg_idx = 0
    asst_idx = 0

    while msg_idx < len(user_msgs) or asst_idx < len(asst_msgs):
        chunk_user: list[str] = []
        chunk_asst: list[str] = []
        current_size = 0

        while msg_idx < len(user_msgs) and current_size < available:
            msg = user_msgs[msg_idx]
            msg_size = len(msg) + 10  # JSON overhead
            if current_size + msg_size > available and chunk_user:
                break
            chunk_user.append(msg)
            current_size += msg_size
            msg_idx += 1

        while asst_idx < len(asst_msgs) and current_size < available:
            msg = asst_msgs[asst_idx]
            msg_size = len(msg) + 10
            if current_size + msg_size > available and chunk_asst:
                break
            chunk_asst.append(msg)
            current_size += msg_size
            asst_idx += 1

        if not chunk_user and not chunk_asst:
            break

        chunk = {
            **base,
            "user_messages": chunk_user,
            "assistant_summaries": chunk_asst,
        }
        chunks.append(chunk)

    # Number the chunks
    for i, chunk in enumerate(chunks, 1):
        chunk["chunk"] = i
        chunk["total_chunks"] = len(chunks)

    return chunks if chunks else [{**base, "user_messages": [], "assistant_summaries": [], "chunk": 1, "total_chunks": 1}]


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def main() -> None:
    import argparse

    parser = argparse.ArgumentParser(
        description="Extract high-signal content from a Claude Code session JSONL file."
    )
    parser.add_argument("session_file", help="Path to session JSONL file")
    parser.add_argument(
        "--max-chars",
        type=int,
        default=DEFAULT_MAX_CHARS,
        help=f"Max chars per chunk (default: {DEFAULT_MAX_CHARS})",
    )

    args = parser.parse_args()

    path = Path(args.session_file)
    if not path.is_file():
        print(f"ERROR: File not found: {args.session_file}", file=sys.stderr)
        sys.exit(1)

    data = extract_session(args.session_file)
    chunks = chunk_extraction(data, args.max_chars)

    for chunk in chunks:
        print(json.dumps(chunk, ensure_ascii=False))


if __name__ == "__main__":
    main()
