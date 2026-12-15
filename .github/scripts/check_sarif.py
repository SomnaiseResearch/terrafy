#!/usr/bin/env python3
"""Fail a job when CodeQL SARIF output contains error or warning results.

Private repositories without GitHub Advanced Security cannot upload SARIF to code scanning, so the CodeQL workflow
keeps the results as files and gates on them here instead. A result counts when its effective level (its own
``level``, else the rule's default configuration, else SARIF's default ``warning``) is ``error`` or ``warning``.
``note`` results are listed but do not fail the job.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any, Final

_FAILING_LEVELS: Final = frozenset({"error", "warning"})


def _rule_levels(run: dict[str, Any]) -> dict[str, str]:
    """Maps rule ids to their default level, from the driver and every extension."""
    levels: dict[str, str] = {}
    tool = run.get("tool", {})
    components = [tool.get("driver", {}), *tool.get("extensions", [])]
    for component in components:
        for rule in component.get("rules", []) or []:
            rule_id = rule.get("id")
            level = rule.get("defaultConfiguration", {}).get("level")
            if isinstance(rule_id, str) and isinstance(level, str):
                levels[rule_id] = level
    return levels


def _location(result: dict[str, Any]) -> str:
    for location in result.get("locations", []) or []:
        physical = location.get("physicalLocation", {})
        uri = physical.get("artifactLocation", {}).get("uri", "?")
        line = physical.get("region", {}).get("startLine", "?")
        return f"{uri}:{line}"
    return "?"


def check(paths: list[Path]) -> int:
    """Prints every result and returns how many fail the gate."""
    failing = 0
    seen = 0
    for path in paths:
        document = json.loads(path.read_text(encoding="utf-8"))
        for run in document.get("runs", []) or []:
            levels = _rule_levels(run)
            for result in run.get("results", []) or []:
                seen += 1
                rule_id = result.get("ruleId", "?")
                level = result.get("level") or levels.get(rule_id) or "warning"
                message = result.get("message", {}).get("text", "").splitlines()[0:1]
                text = message[0] if message else ""
                print(f"{level:7} {rule_id} {_location(result)} {text}")
                if level in _FAILING_LEVELS:
                    failing += 1
    print(f"{seen} result(s) in {len(paths)} file(s), {failing} at level error or warning")
    return failing


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="directory that holds the .sarif files")
    args = parser.parse_args(argv)
    paths = sorted(args.directory.glob("*.sarif"))
    if not paths:
        print(f"no SARIF files in {args.directory}", file=sys.stderr)
        return 2
    return 1 if check(paths) else 0


if __name__ == "__main__":
    sys.exit(main())
