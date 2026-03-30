#!/usr/bin/env python3
"""
instinct-cli.py — Project-scoped instinct management for continuous-learning.

All storage lives under <git-root>/.claude/learning/.
Commands: status, import, export, evolve, prune
"""

import argparse
import json
import os
import re
import subprocess
import sys
from collections import defaultdict
from datetime import datetime, timedelta, timezone
from pathlib import Path

# ---------------------------------------------------------------------------
# Constants
# ---------------------------------------------------------------------------

ALLOWED_INSTINCT_EXTENSIONS = (".yaml", ".yml", ".md")
PENDING_TTL_DAYS = 30
PENDING_EXPIRY_WARNING_DAYS = 7

# Blocked system directories for path validation
_BLOCKED_PREFIXES = (
    "/etc",
    "/bin",
    "/sbin",
    "/usr/bin",
    "/usr/sbin",
    "/var",
    "/boot",
    "/proc",
    "/sys",
    "/dev",
)

# ---------------------------------------------------------------------------
# Project / directory detection
# ---------------------------------------------------------------------------


def detect_learning_dir() -> dict:
    """Find git root via git rev-parse --git-common-dir and derive all paths."""
    try:
        git_common = subprocess.check_output(
            ["git", "rev-parse", "--git-common-dir"],
            stderr=subprocess.DEVNULL,
            text=True,
        ).strip()
    except (subprocess.CalledProcessError, FileNotFoundError):
        print("ERROR: Not inside a git repository.", file=sys.stderr)
        sys.exit(1)

    git_root = Path(git_common).resolve().parent
    if git_common == ".git":
        git_root = Path.cwd().resolve()
    else:
        git_root = Path(git_common).resolve().parent

    learning_dir = git_root / ".claude" / "learning"

    project = {
        "name": git_root.name,
        "root": str(git_root),
        "learning_dir": learning_dir,
        "instincts_personal": learning_dir / "instincts" / "personal",
        "instincts_inherited": learning_dir / "instincts" / "inherited",
        "evolved_dir": learning_dir / "evolved",
        "observations_file": learning_dir / "observations.jsonl",
    }

    _ensure_dirs(project)
    return project


def _ensure_dirs(project: dict) -> None:
    """Create all subdirectories under learning_dir."""
    for key in (
        "instincts_personal",
        "instincts_inherited",
        "evolved_dir",
    ):
        project[key].mkdir(parents=True, exist_ok=True)
    # Also ensure pending dir exists for prune
    pending = project["learning_dir"] / "instincts" / "pending"
    pending.mkdir(parents=True, exist_ok=True)
    # Evolved subdirs
    for sub in ("skills", "commands", "agents"):
        (project["evolved_dir"] / sub).mkdir(parents=True, exist_ok=True)


# ---------------------------------------------------------------------------
# Parsing / validation helpers
# ---------------------------------------------------------------------------


def parse_instinct_file(content: str) -> dict:
    """Parse an instinct file (YAML front-matter or plain markdown) into a dict.

    Supports YAML files with fields like:
        id, domain, trigger, action, confidence, source, created, tags
    Also supports markdown files with a YAML front-matter block (--- delimited).
    """
    result = {
        "id": "",
        "domain": "general",
        "trigger": "",
        "action": "",
        "confidence": 0.5,
        "source": "unknown",
        "created": "",
        "tags": [],
        "raw": content,
    }

    lines = content.strip().splitlines()
    if not lines:
        return result

    # Detect YAML front-matter (--- block)
    yaml_lines = []
    body_lines = []
    if lines[0].strip() == "---":
        in_frontmatter = True
        for line in lines[1:]:
            if line.strip() == "---":
                in_frontmatter = False
                continue
            if in_frontmatter:
                yaml_lines.append(line)
            else:
                body_lines.append(line)
    else:
        # Treat entire content as YAML-ish
        yaml_lines = lines

    # Simple YAML key-value extraction (no full YAML parser dependency)
    for line in yaml_lines:
        m = re.match(r"^(\w[\w-]*)\s*:\s*(.*)$", line)
        if not m:
            continue
        key = m.group(1).strip().lower()
        val = m.group(2).strip()
        # Strip quotes
        if len(val) >= 2 and val[0] in ('"', "'") and val[-1] == val[0]:
            val = val[1:-1]
        if key in ("id", "domain", "trigger", "action", "source", "created"):
            result[key] = val
        elif key == "confidence":
            try:
                result["confidence"] = float(val)
            except ValueError:
                pass
        elif key == "tags":
            # tags: [a, b, c] or tags: a, b, c
            val = val.strip("[]")
            result["tags"] = [t.strip().strip("'\"") for t in val.split(",") if t.strip()]

    if body_lines and not result["action"]:
        result["action"] = "\n".join(body_lines).strip()

    return result


def _validate_file_path(path_str: str, must_exist: bool = True) -> Path:
    """Validate a file path — block system dirs, optional existence check."""
    p = Path(path_str).resolve()
    p_str = str(p)

    for prefix in _BLOCKED_PREFIXES:
        if p_str.startswith(prefix):
            print(f"ERROR: Path is in a blocked system directory: {p_str}", file=sys.stderr)
            sys.exit(1)

    if must_exist and not p.exists():
        print(f"ERROR: File not found: {p_str}", file=sys.stderr)
        sys.exit(1)

    return p


def _validate_instinct_id(instinct_id: str) -> str:
    """Validate an instinct ID — block path traversal and dangerous chars."""
    if not instinct_id:
        print("ERROR: Empty instinct ID.", file=sys.stderr)
        sys.exit(1)

    if ".." in instinct_id or "/" in instinct_id or "\\" in instinct_id:
        print(f"ERROR: Invalid instinct ID (path traversal attempt): {instinct_id}", file=sys.stderr)
        sys.exit(1)

    if not re.match(r"^[\w][\w\-\.]*$", instinct_id):
        print(f"ERROR: Invalid instinct ID (bad characters): {instinct_id}", file=sys.stderr)
        sys.exit(1)

    return instinct_id


def _yaml_quote(value: str) -> str:
    """Quote a value for safe YAML output."""
    if not value:
        return '""'
    # Quote if it contains special chars
    if any(c in value for c in (":", "#", "'", '"', "\n", "{", "}", "[", "]", ",", "&", "*", "?", "|", "-", "<", ">", "=", "!", "%", "@", "`")):
        escaped = value.replace("\\", "\\\\").replace('"', '\\"')
        return f'"{escaped}"'
    return value


# ---------------------------------------------------------------------------
# Instinct loading
# ---------------------------------------------------------------------------


def _load_instincts_from_dir(directory: Path, source_type: str, scope_label: str) -> list[dict]:
    """Load all instinct files from a directory."""
    instincts = []
    if not directory.is_dir():
        return instincts

    for ext in ALLOWED_INSTINCT_EXTENSIONS:
        for fpath in sorted(directory.glob(f"*{ext}")):
            if not fpath.is_file():
                continue
            try:
                content = fpath.read_text(encoding="utf-8")
            except (OSError, UnicodeDecodeError) as e:
                print(f"WARNING: Could not read {fpath}: {e}", file=sys.stderr)
                continue

            parsed = parse_instinct_file(content)
            parsed["_file"] = str(fpath)
            parsed["_source_type"] = source_type
            parsed["_scope"] = scope_label
            if not parsed["id"]:
                parsed["id"] = fpath.stem
            instincts.append(parsed)

    return instincts


def _parse_created_date(file_path: str) -> datetime | None:
    """Try to extract created date from an instinct file."""
    try:
        content = Path(file_path).read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError):
        return None

    parsed = parse_instinct_file(content)
    date_str = parsed.get("created", "")
    if not date_str:
        return None

    for fmt in ("%Y-%m-%d", "%Y-%m-%dT%H:%M:%S", "%Y-%m-%dT%H:%M:%SZ", "%Y-%m-%d %H:%M:%S"):
        try:
            return datetime.strptime(date_str, fmt).replace(tzinfo=timezone.utc)
        except ValueError:
            continue
    return None


def load_all_instincts(project: dict) -> list[dict]:
    """Load instincts from personal + inherited dirs."""
    instincts = []
    instincts.extend(
        _load_instincts_from_dir(project["instincts_personal"], "personal", "project/personal")
    )
    instincts.extend(
        _load_instincts_from_dir(project["instincts_inherited"], "inherited", "project/inherited")
    )
    return instincts


def _print_instincts_by_domain(instincts: list[dict]) -> None:
    """Group and print instincts by domain."""
    by_domain: dict[str, list[dict]] = defaultdict(list)
    for inst in instincts:
        by_domain[inst.get("domain", "general")].append(inst)

    for domain in sorted(by_domain.keys()):
        group = by_domain[domain]
        print(f"\n  [{domain}] ({len(group)} instincts)")
        for inst in group:
            conf = inst.get("confidence", 0.5)
            scope = inst.get("_scope", "?")
            trigger = inst.get("trigger", "(no trigger)")
            if len(trigger) > 60:
                trigger = trigger[:57] + "..."
            print(f"    - [{conf:.1f}] {inst['id']:30s}  {trigger}  ({scope})")


# ---------------------------------------------------------------------------
# Commands
# ---------------------------------------------------------------------------


def cmd_status(args: argparse.Namespace) -> None:
    """Show project instinct status."""
    project = detect_learning_dir()
    instincts = load_all_instincts(project)

    print(f"Project: {project['name']}")
    print(f"Root:    {project['root']}")
    print(f"Storage: {project['learning_dir']}")
    print()

    personal = [i for i in instincts if i["_source_type"] == "personal"]
    inherited = [i for i in instincts if i["_source_type"] == "inherited"]

    print(f"Instincts: {len(instincts)} total")
    print(f"  personal:  {len(personal)}")
    print(f"  inherited: {len(inherited)}")

    if instincts:
        _print_instincts_by_domain(instincts)

    # Observation stats
    obs_file = project["observations_file"]
    if obs_file.exists():
        try:
            lines = obs_file.read_text(encoding="utf-8").strip().splitlines()
            obs_count = len([l for l in lines if l.strip()])
            print(f"\nObservations: {obs_count}")
        except OSError:
            pass

    # Pending instincts warning
    pending_dir = project["learning_dir"] / "instincts" / "pending"
    if pending_dir.is_dir():
        pending_files = list(pending_dir.iterdir())
        if pending_files:
            now = datetime.now(timezone.utc)
            expiring_soon = 0
            for f in pending_files:
                created = _parse_created_date(str(f))
                if created:
                    age = (now - created).days
                    if age >= PENDING_TTL_DAYS - PENDING_EXPIRY_WARNING_DAYS:
                        expiring_soon += 1
            print(f"\nPending: {len(pending_files)} instincts awaiting review")
            if expiring_soon:
                print(f"  WARNING: {expiring_soon} expiring within {PENDING_EXPIRY_WARNING_DAYS} days")


def cmd_import(args: argparse.Namespace) -> None:
    """Import instincts from a file into the project inherited dir."""
    project = detect_learning_dir()
    source_path = _validate_file_path(args.file, must_exist=True)

    # Read source content
    content = source_path.read_text(encoding="utf-8")

    # Split into individual instinct blocks if multiple documents in one file
    # Support --- separated YAML documents
    documents = re.split(r"\n---\n", content)
    if not documents:
        print("No instinct documents found in file.", file=sys.stderr)
        sys.exit(1)

    existing = load_all_instincts(project)
    existing_ids = {i["id"] for i in existing}

    imported = 0
    skipped = 0
    min_confidence = args.min_confidence if hasattr(args, "min_confidence") and args.min_confidence is not None else 0.0

    for doc in documents:
        doc = doc.strip()
        if not doc:
            continue

        parsed = parse_instinct_file(doc)
        if not parsed["id"]:
            # Generate an ID from trigger
            parsed["id"] = re.sub(r"[^a-z0-9]+", "-", parsed.get("trigger", "unknown")[:40].lower()).strip("-")

        if parsed["confidence"] < min_confidence:
            skipped += 1
            continue

        if parsed["id"] in existing_ids and not args.force:
            print(f"  SKIP (duplicate): {parsed['id']}")
            skipped += 1
            continue

        _validate_instinct_id(parsed["id"])

        # Determine output extension
        ext = source_path.suffix if source_path.suffix in ALLOWED_INSTINCT_EXTENSIONS else ".yaml"
        dest = project["instincts_inherited"] / f"{parsed['id']}{ext}"

        if args.dry_run:
            print(f"  DRY-RUN: would import {parsed['id']} -> {dest}")
        else:
            # Write as YAML
            out_lines = []
            out_lines.append(f"id: {_yaml_quote(parsed['id'])}")
            out_lines.append(f"domain: {_yaml_quote(parsed.get('domain', 'general'))}")
            out_lines.append(f"trigger: {_yaml_quote(parsed.get('trigger', ''))}")
            out_lines.append(f"action: {_yaml_quote(parsed.get('action', ''))}")
            out_lines.append(f"confidence: {parsed.get('confidence', 0.5)}")
            out_lines.append(f"source: {_yaml_quote(parsed.get('source', 'import'))}")
            if parsed.get("created"):
                out_lines.append(f"created: {_yaml_quote(parsed['created'])}")
            else:
                out_lines.append(f"created: {datetime.now(timezone.utc).strftime('%Y-%m-%d')}")
            if parsed.get("tags"):
                tags_str = ", ".join(parsed["tags"])
                out_lines.append(f"tags: [{tags_str}]")

            dest.write_text("\n".join(out_lines) + "\n", encoding="utf-8")
            print(f"  IMPORTED: {parsed['id']} -> {dest}")

        existing_ids.add(parsed["id"])
        imported += 1

    print(f"\nDone: {imported} imported, {skipped} skipped")


def cmd_export(args: argparse.Namespace) -> None:
    """Export project instincts."""
    project = detect_learning_dir()
    instincts = load_all_instincts(project)

    # Filter by domain if specified
    if args.domain:
        instincts = [i for i in instincts if i.get("domain", "general") == args.domain]

    # Filter by min confidence
    if args.min_confidence is not None:
        instincts = [i for i in instincts if i.get("confidence", 0.5) >= args.min_confidence]

    if not instincts:
        print("No instincts match the given filters.")
        return

    # Build export documents
    documents = []
    for inst in instincts:
        lines = []
        lines.append(f"id: {_yaml_quote(inst['id'])}")
        lines.append(f"domain: {_yaml_quote(inst.get('domain', 'general'))}")
        lines.append(f"trigger: {_yaml_quote(inst.get('trigger', ''))}")
        lines.append(f"action: {_yaml_quote(inst.get('action', ''))}")
        lines.append(f"confidence: {inst.get('confidence', 0.5)}")
        lines.append(f"source: {_yaml_quote(inst.get('source', 'unknown'))}")
        if inst.get("created"):
            lines.append(f"created: {_yaml_quote(inst['created'])}")
        if inst.get("tags"):
            tags_str = ", ".join(inst["tags"])
            lines.append(f"tags: [{tags_str}]")
        documents.append("\n".join(lines))

    output = "\n---\n".join(documents) + "\n"

    if args.output:
        out_path = _validate_file_path(args.output, must_exist=False)
        out_path.write_text(output, encoding="utf-8")
        print(f"Exported {len(instincts)} instincts to {out_path}")
    else:
        print(output)


def cmd_evolve(args: argparse.Namespace) -> None:
    """Cluster instincts into skill/command/agent candidates."""
    project = detect_learning_dir()
    instincts = load_all_instincts(project)

    if not instincts:
        print("No instincts to evolve.")
        return

    # Cluster by domain
    by_domain: dict[str, list[dict]] = defaultdict(list)
    for inst in instincts:
        by_domain[inst.get("domain", "general")].append(inst)

    total_generated = 0

    for domain, group in sorted(by_domain.items()):
        if len(group) < 2:
            continue

        # High-confidence instincts are skill candidates
        high_conf = [i for i in group if i.get("confidence", 0.5) >= 0.7]
        if high_conf:
            _generate_evolved(
                project,
                category="skills",
                domain=domain,
                instincts=high_conf,
                label=f"Skill candidate from {len(high_conf)} high-confidence instincts",
            )
            total_generated += 1

        # Groups with consistent triggers are command candidates
        trigger_groups: dict[str, list[dict]] = defaultdict(list)
        for inst in group:
            trigger_key = inst.get("trigger", "")[:30].lower().strip()
            if trigger_key:
                trigger_groups[trigger_key].append(inst)

        for trigger_key, t_group in trigger_groups.items():
            if len(t_group) >= 2:
                _generate_evolved(
                    project,
                    category="commands",
                    domain=domain,
                    instincts=t_group,
                    label=f"Command candidate: repeated trigger pattern '{trigger_key}'",
                )
                total_generated += 1

        # Large groups suggest agent candidates
        if len(group) >= 5:
            _generate_evolved(
                project,
                category="agents",
                domain=domain,
                instincts=group,
                label=f"Agent candidate from {len(group)} instincts in domain '{domain}'",
            )
            total_generated += 1

    print(f"\nEvolution complete: {total_generated} candidates generated in {project['evolved_dir']}")


def _generate_evolved(
    project: dict,
    category: str,
    domain: str,
    instincts: list[dict],
    label: str,
) -> None:
    """Write an evolved candidate file."""
    out_dir = project["evolved_dir"] / category
    out_dir.mkdir(parents=True, exist_ok=True)

    timestamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    safe_domain = re.sub(r"[^a-z0-9]+", "-", domain.lower()).strip("-") or "general"
    filename = f"{safe_domain}-{timestamp}.yaml"
    out_path = out_dir / filename

    lines = []
    lines.append(f"# {label}")
    lines.append(f"category: {category}")
    lines.append(f"domain: {_yaml_quote(domain)}")
    lines.append(f"generated: {datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')}")
    lines.append(f"instinct_count: {len(instincts)}")
    lines.append("instincts:")
    for inst in instincts:
        lines.append(f"  - id: {_yaml_quote(inst['id'])}")
        lines.append(f"    trigger: {_yaml_quote(inst.get('trigger', ''))}")
        lines.append(f"    action: {_yaml_quote(inst.get('action', ''))}")
        lines.append(f"    confidence: {inst.get('confidence', 0.5)}")

    out_path.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"  [{category}] {out_path.name}: {label}")


def cmd_prune(args: argparse.Namespace) -> None:
    """Prune expired pending instincts."""
    project = detect_learning_dir()
    pending_dirs = _collect_pending_dirs(project)

    max_age = args.max_age if hasattr(args, "max_age") and args.max_age is not None else PENDING_TTL_DAYS
    now = datetime.now(timezone.utc)
    pruned = 0
    kept = 0

    for pending_dir in pending_dirs:
        if not pending_dir.is_dir():
            continue

        for fpath in sorted(pending_dir.iterdir()):
            if not fpath.is_file():
                continue
            if fpath.suffix not in ALLOWED_INSTINCT_EXTENSIONS:
                continue

            created = _parse_created_date(str(fpath))
            if created is None:
                # Fall back to file mtime
                try:
                    mtime = datetime.fromtimestamp(fpath.stat().st_mtime, tz=timezone.utc)
                    created = mtime
                except OSError:
                    continue

            age_days = (now - created).days
            if age_days >= max_age:
                if args.dry_run:
                    if not args.quiet:
                        print(f"  DRY-RUN: would prune {fpath.name} (age: {age_days}d)")
                else:
                    fpath.unlink()
                    if not args.quiet:
                        print(f"  PRUNED: {fpath.name} (age: {age_days}d)")
                pruned += 1
            else:
                kept += 1

    if not args.quiet:
        print(f"\nPrune complete: {pruned} removed, {kept} kept (max age: {max_age}d)")


def _collect_pending_dirs(project: dict) -> list[Path]:
    """Collect pending instinct directories under learning_dir."""
    pending = project["learning_dir"] / "instincts" / "pending"
    return [pending]


def cmd_retroactive(args: argparse.Namespace) -> None:
    """Learn from historical session files."""
    project = detect_learning_dir()

    # Find sessions directory
    sessions_dir = Path(project["root"]) / ".claude" / "sessions"
    if args.session:
        # Single session mode
        session_path = Path(args.session)
        if not session_path.is_file():
            # Try as a name within sessions_dir
            session_path = sessions_dir / args.session
        if not session_path.is_file():
            print(f"ERROR: Session file not found: {args.session}", file=sys.stderr)
            sys.exit(1)
        session_files = [session_path]
    else:
        if not sessions_dir.is_dir():
            print(f"ERROR: Sessions directory not found: {sessions_dir}", file=sys.stderr)
            sys.exit(1)
        session_files = sorted(sessions_dir.glob("*.jsonl"))

    if not session_files:
        print("No session files found.")
        return

    # Load manifest to show status
    manifest_path = project["learning_dir"] / "retroactive-manifest.json"
    manifest: dict = {"version": 1, "processed": {}}
    if manifest_path.is_file():
        try:
            manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
        except (json.JSONDecodeError, OSError):
            pass

    processed = manifest.get("processed", {})

    # Filter
    if args.force:
        to_process = session_files
    else:
        to_process = [f for f in session_files if f.name not in processed]

    total = len(session_files)
    already = total - len(to_process)

    print(f"Sessions: {total} total, {already} already processed, {len(to_process)} remaining")

    if not to_process:
        print("All sessions already processed. Use --force to re-process.")
        return

    # Apply batch size
    batch_size = args.batch_size
    if batch_size and len(to_process) > batch_size:
        to_process = to_process[:batch_size]
        print(f"Processing batch of {batch_size} (use --batch-size to change)")

    if args.dry_run:
        print("\nDRY RUN — would process:")
        for f in to_process:
            try:
                lines = sum(1 for _ in f.open())
            except OSError:
                lines = 0
            status = "(force re-process)" if f.name in processed else ""
            print(f"  {f.name} ({lines} lines) {status}")
        return

    # Shell out to retroactive-learn.sh
    script_dir = Path(__file__).resolve().parent
    learn_script = script_dir / "retroactive-learn.sh"

    if not learn_script.is_file():
        print(f"ERROR: Script not found: {learn_script}", file=sys.stderr)
        sys.exit(1)

    session_list = ",".join(str(f) for f in to_process)
    cmd = ["bash", str(learn_script), "--sessions", session_list]
    if args.force:
        cmd.append("--force")
    if hasattr(args, "verbose") and args.verbose:
        cmd.append("--verbose")

    try:
        result = subprocess.run(cmd, check=False)
        sys.exit(result.returncode)
    except KeyboardInterrupt:
        print("\nInterrupted.")
        sys.exit(130)


# ---------------------------------------------------------------------------
# CLI entry point
# ---------------------------------------------------------------------------


def main() -> None:
    parser = argparse.ArgumentParser(
        prog="instinct-cli",
        description="Project-scoped instinct management for continuous-learning.",
    )
    subparsers = parser.add_subparsers(dest="command", required=True)

    # --- status ---
    sp_status = subparsers.add_parser("status", help="Show project instinct status")
    sp_status.set_defaults(func=cmd_status)

    # --- import ---
    sp_import = subparsers.add_parser("import", help="Import instincts into project")
    sp_import.add_argument("file", help="Path to instinct file to import")
    sp_import.add_argument("--dry-run", action="store_true", help="Preview without writing")
    sp_import.add_argument("--force", action="store_true", help="Overwrite existing duplicates")
    sp_import.add_argument(
        "--min-confidence", type=float, default=0.0, help="Minimum confidence threshold"
    )
    sp_import.set_defaults(func=cmd_import)

    # --- export ---
    sp_export = subparsers.add_parser("export", help="Export project instincts")
    sp_export.add_argument("--domain", help="Filter by domain")
    sp_export.add_argument(
        "--min-confidence", type=float, default=None, help="Minimum confidence threshold"
    )
    sp_export.add_argument("--output", "-o", help="Output file path (stdout if omitted)")
    sp_export.set_defaults(func=cmd_export)

    # --- evolve ---
    sp_evolve = subparsers.add_parser(
        "evolve", help="Cluster instincts into skill/command/agent candidates"
    )
    sp_evolve.set_defaults(func=cmd_evolve)

    # --- prune ---
    sp_prune = subparsers.add_parser("prune", help="Prune expired pending instincts")
    sp_prune.add_argument(
        "--max-age", type=int, default=PENDING_TTL_DAYS, help=f"Max age in days (default: {PENDING_TTL_DAYS})"
    )
    sp_prune.add_argument("--dry-run", action="store_true", help="Preview without deleting")
    sp_prune.add_argument("--quiet", "-q", action="store_true", help="Suppress per-file output")
    sp_prune.set_defaults(func=cmd_prune)

    # --- retroactive ---
    sp_retro = subparsers.add_parser(
        "retroactive", help="Learn from historical session files"
    )
    sp_retro.add_argument("--session", help="Process a specific session file")
    sp_retro.add_argument(
        "--batch-size",
        type=int,
        default=10,
        help="Max sessions to process in one run (default: 10)",
    )
    sp_retro.add_argument(
        "--dry-run", action="store_true", help="Preview without running analysis"
    )
    sp_retro.add_argument(
        "--force", action="store_true", help="Re-process already-processed sessions"
    )
    sp_retro.add_argument(
        "--verbose", "-v", action="store_true", help="Show extraction details"
    )
    sp_retro.set_defaults(func=cmd_retroactive)

    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
