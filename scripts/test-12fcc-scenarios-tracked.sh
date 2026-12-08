#!/usr/bin/env bash
# Guard: every recorded 12fcc cassette has a git-tracked scenario rubric,
# and nothing under e2e/conformance/ is gitignored. A broad ignore rule
# (a bare `aps` matches the scenarios/aps/ directory) once kept the
# rubrics out of the repo, so fresh checkouts could not record or grade.
#
# Usage:
#   ./scripts/test-12fcc-scenarios-tracked.sh

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"
CONF=e2e/conformance
fails=0

for dir in "$CONF"/cassettes/*/; do
  sid="$(basename "$dir")"
  if [ -z "$(/usr/bin/git ls-files -- "$CONF/scenarios/aps/$sid/*/scenario.yaml")" ]; then
    echo "FAIL: cassette '$sid' has no tracked $CONF/scenarios/aps/$sid/*/scenario.yaml" >&2
    fails=$((fails + 1))
  fi
done

# Ignored paths: files on disk and the rubric location, tracked or not.
ignored="$( { find "$CONF" -type f -not -path '*/.git/*'; \
              printf '%s\n' "$CONF/scenarios/aps/x/1.0.0/scenario.yaml"; } \
            | /usr/bin/git check-ignore --no-index -v --stdin || true)"
if [ -n "$ignored" ]; then
  echo "FAIL: paths under $CONF/ are gitignored:" >&2
  echo "$ignored" >&2
  fails=$((fails + 1))
fi

if [ "$fails" -ne 0 ]; then
  exit 1
fi
echo "12fcc scenarios tracked: ok"
