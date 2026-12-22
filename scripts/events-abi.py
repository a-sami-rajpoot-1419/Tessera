"""Reads a contract ABI (forge inspect <C> abi --json) on stdin and prints only its events,
sorted and indented, so the generated file is stable under review. Used by `make abi`."""

import json
import sys

events = [e for e in json.load(sys.stdin) if e["type"] == "event"]
events.sort(key=lambda e: e["name"])
print(json.dumps(events, indent=1, sort_keys=True))
