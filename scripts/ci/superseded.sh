#!/usr/bin/env bash
# Succeeds when main has moved on and changed the given paths since this commit. The newer
# commit's own run deploys them, so an older or repeated run must not put old code back.
set -euo pipefail
git fetch --quiet --depth=1 origin main
if git diff --quiet HEAD FETCH_HEAD -- "$@"; then exit 1; fi
echo "::notice::A newer commit on main changes $*; its own run deploys it."
