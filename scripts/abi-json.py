"""Reads a contract ABI (forge inspect <C> abi --json) on stdin and prints it with entries
sorted by kind and name and keys sorted, so the generated file is stable under review.
Used by `make abi`; `make abi-check` fails when a committed ABI differs from the contracts."""

import json
import sys

entries = json.load(sys.stdin)
entries.sort(key=lambda e: (e["type"], e.get("name", "")))
print(json.dumps(entries, indent=1, sort_keys=True))
