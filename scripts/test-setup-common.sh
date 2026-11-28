#!/usr/bin/env bash
# Shared harness for test-setup-*.sh: stub `aps` and `curl` on PATH, a
# throwaway HOME/XDG/APS_DATA_PATH per case, and assertions on the recorded
# calls and output. Sourced, not run.
#
# Stub knobs (environment of the script under test):
#   STUB_PROFILE_MISSING=1   `aps profile show` fails
#   STUB_MIGRATE=<json>      body of `aps migrate services --dry-run --format json`
#   STUB_TEST_FAIL=1         `aps service test` fails
#   STUB_ADD_FAIL=1          `aps service add` fails
#   STUB_SECRET_FAIL=1       `aps profile secret ...` fails
#
# `aps profile secret set P NAME` keeps its stdin in $CASE/store/NAME;
# `aps profile secret list P` lists that directory.
#   STUB_CURL_BODY=<text>    curl response body

# Not sourced by a test: nothing to do.
[ -n "${BASH_SOURCE[1]:-}" ] || exit 0

# shellcheck disable=SC2034 # used by the sourcing test
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"

# Each call is recorded as one line: the arguments joined by a space.
cat >"$work/bin/aps" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_DIR/calls"
case "$1 $2" in
  "profile show") [ -z "${STUB_PROFILE_MISSING:-}" ] || exit 3 ;;
  "migrate services")
    case " $* " in
      *" --format json "*) printf '%s\n' "${STUB_MIGRATE:-[]}" ;;
      *) printf 'migration preview\n' ;;
    esac ;;
  "profile secret")
    [ -z "${STUB_SECRET_FAIL:-}" ] || { echo "secret store refused" >&2; exit 1; }
    mkdir -p "$STUB_DIR/store"
    case "$3" in
      set) cat >"$STUB_DIR/store/$5" ;;
      list) ls "$STUB_DIR/store" ;;
    esac ;;
  "service add") [ -z "${STUB_ADD_FAIL:-}" ] || { echo "add refused" >&2; exit 1; } ;;
  "service test") [ -z "${STUB_TEST_FAIL:-}" ] || { echo "invalid" >&2; exit 1; } ;;
  "service status") echo "lifecycle: configured" ;;
esac
exit 0
STUB
# curl: argv to curls, stdin (the -K - config) to curl-stdin.
cat >"$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_DIR/curls"
cat >"$STUB_DIR/curl-stdin"
printf '%s\n' "${STUB_CURL_BODY:-{\"ok\":true,\"result\":true}}"
STUB
chmod +x "$work/bin/aps" "$work/bin/curl"

fails=0
CASE=""
RC=0

# new_case NAME [profile]: fresh dirs, empty call logs.
new_case() {
  CASE="$work/$1"
  mkdir -p "$CASE/home" "$CASE/data" "$CASE/config"
  : >"$CASE/calls"
  : >"$CASE/curls"
  CASE_NAME="$1"
}

# run_script SCRIPT [VAR=val ...] -- ARGS...  (stdin from STDIN_FILE, else /dev/null)
run_script() {
  local script="$1" envs=() in="${STDIN_FILE:-/dev/null}"
  shift
  while [ $# -gt 0 ] && [ "$1" != -- ]; do
    envs+=("$1")
    shift
  done
  shift
  RC=0
  env "${envs[@]+"${envs[@]}"}" \
    PATH="$work/bin:$PATH" STUB_DIR="$CASE" HOME="$CASE/home" \
    XDG_CONFIG_HOME="$CASE/config" XDG_DATA_HOME="$CASE/data" \
    APS_DATA_PATH="$CASE/data/aps" \
    bash "$script" "$@" >"$CASE/out" 2>&1 <"$in" || RC=$?
}

fail() {
  echo "FAIL $CASE_NAME: $*"
  fails=$((fails + 1))
}

expect_rc() { [ "$RC" -eq "$1" ] || fail "exit $RC, want $1"; }
expect_call() { grep -Fq -- "$1" "$CASE/calls" || fail "no aps call containing: $1"; }
expect_no_call() { ! grep -Fq -- "$1" "$CASE/calls" || fail "unexpected aps call containing: $1"; }
expect_out() { grep -Fq -- "$1" "$CASE/out" || fail "output lacks: $1"; }
expect_no_out() { ! grep -Fq -- "$1" "$CASE/out" || fail "output has: $1"; }

# stored_value NAME: what reached `aps profile secret set` on stdin.
stored_value() { cat "$CASE/store/$1" 2>/dev/null; }

expect_stored() { [ -f "$CASE/store/$2" ] || fail "$2 not stored"; }
expect_not_stored() { [ ! -f "$CASE/store/$2" ] || fail "$2 stored"; }

# expect_stored_value NAME VALUE: stdin carried exactly VALUE (no newline added).
expect_stored_value() {
  [ "$(stored_value "$1")" = "$2" ] || fail "$1 stored as a different value"
  [ "$(wc -c <"$CASE/store/$1" | tr -d ' ')" -eq "${#2}" ] || fail "$1 stored with a different length"
}

# expect_no_secret VALUE: not in aps argv, curl argv, output.
expect_no_secret() {
  local f
  for f in calls curls out; do
    ! grep -Fq -- "$1" "$CASE/$f" || fail "secret value leaked into $f"
  done
}

finish_tests() {
  if [ "$fails" -gt 0 ]; then
    echo "$fails failure(s)"
    exit 1
  fi
  echo "all passed"
}
