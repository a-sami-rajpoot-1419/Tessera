#!/usr/bin/env bash
# Benchmark runs record the commit they ran at, so they refuse a tree with uncommitted
# changes to tracked files: the recorded commit must be the code that ran.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "uncommitted changes: commit first, so the benchmark is tied to a commit" >&2
  git status --short --untracked-files=no >&2
  exit 1
fi
