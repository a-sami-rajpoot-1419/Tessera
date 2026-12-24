#!/usr/bin/env bash
# Decides which CI jobs a run needs, and which deployments it may make, from the files that
# changed. Prints key=true|false lines for $GITHUB_OUTPUT.
#
#   BASE=<sha> HEAD=<sha> scripts/ci/changes.sh        a push or a pull request
#   ALL=true DEPLOY=none|site|relayers|both scripts/ci/changes.sh   scheduled or by hand
set -euo pipefail

ALL=${ALL:-false} DEPLOY=${DEPLOY:-none}
FILES=
if [ "$ALL" != true ]; then
  # A new branch or a rewritten history has no usable base: run everything.
  if git cat-file -e "${BASE:-none}^{commit}" 2>/dev/null; then
    FILES=$(git diff --name-only --no-renames "$BASE" "${HEAD:?}")
  else
    ALL=true
  fi
fi

changed() { # key regex: the job's inputs, plus the files every job depends on
  local v=false
  if [ "$ALL" = true ] || grep -qE "^(\.github/workflows/ci\.yml|scripts/ci/)|$2" <<<"$FILES"; then v=true; fi
  echo "$1=$v"
}
changed evm '^(contracts-evm/|scripts/abi-|relayer/internal/contracts/|frontend/lib/abi/|test-vectors/|Makefile$|\.gitmodules$)'
changed cosmwasm '^(contracts-cosmwasm/|test-vectors/|Makefile$)'
# The relayer's tests read fixtures of both contract suites, and the website's compare its
# constants with the contracts and the relayer.
changed go '^(relayer/|tools/|test-vectors/|deployments/|contracts-evm/|contracts-cosmwasm/contracts/eth-light-client/tests/)'
changed frontend '^(frontend/|docs/diagrams/|test-vectors/|deployments/|relayer/internal/(config|contracts|cosmwasm)/|contracts-evm/src/)'
changed deploy_files '^(deploy/|scripts/)'

# What ships. Tests and documentation inside a component do not change it.
ships() { # key target regex
  local v=false
  case $DEPLOY in
    both | "$2") v=true ;;
    none) if [ "${PUSH:-false}" = true ] && grep -vE '(_test\.go|\.test\.tsx?|\.md)$' <<<"$FILES" | grep -qE "$3"; then v=true; fi ;;
  esac
  echo "$1=$v"
}
ships ship_site site '^frontend/'
ships ship_relayers relayers '^(relayer/|deploy/relayers/compose\.yml$|deployments/testnet\.json$)'
