#!/usr/bin/env python3
# Copyright 2026 Deutsche Telekom AG
#
# SPDX-License-Identifier: Apache-2.0

"""Report field index keys written as string literals in Go files.

Two places are checked, across line breaks:

- every key of a `MatchingFields{...}` composite literal
- the third argument (the index key) of an `IndexField(...)` call

`metadata.name` and `metadata.namespace` are API-server-supported field
selectors, not cache indexes, and are not reported.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

MATCHING_FIELDS = re.compile(r"\bMatchingFields\{")
INDEX_FIELD = re.compile(r"\bIndexField\(")
SERVER_FIELDS = {"metadata.name", "metadata.namespace"}
OPEN = "([{"
CLOSE = ")]}"


def _skip_space(text: str, pos: int) -> int:
    while pos < len(text):
        if text[pos].isspace():
            pos += 1
        elif text.startswith("//", pos):
            end = text.find("\n", pos)
            pos = len(text) if end < 0 else end + 1
        elif text.startswith("/*", pos):
            end = text.find("*/", pos + 2)
            pos = len(text) if end < 0 else end + 2
        else:
            return pos
    return pos


def _string_end(text: str, pos: int) -> int:
    """Return the index after the Go string or rune literal starting at pos."""
    quote = text[pos]
    pos += 1
    while pos < len(text):
        char = text[pos]
        if char == "\\" and quote != "`":
            pos += 2
            continue
        if char == quote:
            return pos + 1
        pos += 1
    return pos


def _literal_at(text: str, pos: int) -> str | None:
    if pos >= len(text) or text[pos] not in "\"`":
        return None
    end = _string_end(text, pos)
    return text[pos + 1:end - 1]


def _top_level_starts(text: str, pos: int):
    """Yield the start of every top-level element until the enclosing bracket closes."""
    depth = 0
    yield _skip_space(text, pos)
    while pos < len(text):
        pos = _skip_space(text, pos)
        if pos >= len(text):
            return
        char = text[pos]
        if char in "\"`'":
            pos = _string_end(text, pos)
            continue
        if char in OPEN:
            depth += 1
        elif char in CLOSE:
            if depth == 0:
                return
            depth -= 1
        elif char == "," and depth == 0:
            yield _skip_space(text, pos + 1)
        pos += 1


def _line(text: str, pos: int) -> int:
    return text.count("\n", 0, pos) + 1


def findings(path: str) -> list[dict]:
    text = Path(path).read_text(encoding="utf-8", errors="replace")
    found = []

    for match in MATCHING_FIELDS.finditer(text):
        for start in _top_level_starts(text, match.end()):
            key = _literal_at(text, start)
            if key is not None and key not in SERVER_FIELDS:
                found.append((start, f'MatchingFields key "{key}" is a string literal'))

    for match in INDEX_FIELD.finditer(text):
        for index, start in enumerate(_top_level_starts(text, match.end())):
            if index < 2:
                continue
            key = _literal_at(text, start)
            if key is not None:
                found.append((start, f'IndexField key "{key}" is a string literal'))
            break

    return [
        {"file": path, "line": _line(text, pos), "detail": detail}
        for pos, detail in sorted(found)
    ]


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("files", nargs="*")
    args = parser.parse_args(argv)
    for path in args.files:
        for entry in findings(path):
            print(json.dumps(entry))
    return 0


if __name__ == "__main__":
    sys.exit(main())
