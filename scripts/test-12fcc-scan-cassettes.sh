#!/usr/bin/env bash
# Tests for scripts/12fcc-scan-cassettes.sh. Hermetic: temp dirs only.
# Covers the username check: a username that is also an ordinary word
# ("runner" on hosted CI) must not flag prose, while the same name in a
# home path or a user-like field must.
#
# Usage:
#   ./scripts/test-12fcc-scan-cassettes.sh

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/12fcc-scan-cassettes.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fails=0

# run <name> <want-exit> <cassette-line>: scan one capture as USER=runner.
run() {
  local name="$1" want="$2" line="$3" conf="$work/$1" rc
  mkdir -p "$conf/cassettes/s/steps/a"
  printf '%s\n' "$line" > "$conf/cassettes/s/steps/a/stdout.txt"
  set +e
  env -i PATH="$PATH" HOME="$work/nohome" USER=runner APS_12FCC_CONF="$conf" \
    bash "$SCRIPT" >"$work/$name.out" 2>&1
  rc=$?
  set -e
  if [ "$rc" -eq "$want" ]; then
    echo "ok: $name"
  else
    echo "FAIL: $name exit $rc, want $want" >&2
    sed 's/^/    /' "$work/$name.out" >&2
    fails=$((fails + 1))
  fi
}

run prose-word         0 '"description": "Send a prompt to the profile'"'"'s configured runner instead"'
run flag-name          0 '--runner string   runner to use'
run linux-home-path    1 'config: /home/runner/.config/aps/config.yaml'
run macos-home-path    1 'config: /Users/runner/Library/aps'
run user-env           1 'USER=runner'
run username-json      1 '"username": "runner"'
run owner-yaml         1 'owner: runner'
run longer-name-path   0 'path: /home/runner-cache/x'

if [ "$fails" -ne 0 ]; then
  echo "$fails failure(s)" >&2
  exit 1
fi
echo "all passed"
