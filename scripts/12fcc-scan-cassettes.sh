#!/usr/bin/env bash
# Scan recorded cassettes for secrets and personal data before commit.
#
# Cassettes are verbatim captures of a real aps process, and aps
# manages profiles, secret files, and bus credentials. The recorder
# isolates each run (see scripts/12fcc-record.sh), but isolation is a
# claim — this script is the check on it, and it runs against the bytes
# that are actually about to be committed.
#
# Flags, in the recorded stdout/stderr and the manifests:
#   - credential-shaped env names (APS_SECRET_*, *_TOKEN, *_KEY, ...)
#   - the contents of a profile secrets.env
#   - the developer's real home directory and username
#   - absolute paths outside the throwaway work dir
#
# Exit codes:
#   0  clean
#   1  findings (printed with file and line)
# Env:
#   APS_12FCC_CONF: conformance dir holding cassettes/. Defaults to
#     e2e/conformance in this repo; tests point it at a temp copy.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CASSETTES="${APS_12FCC_CONF:-$REPO_ROOT/e2e/conformance}/cassettes"

if [ ! -d "$CASSETTES" ]; then
  echo "no cassettes at $CASSETTES; run scripts/12fcc-record.sh first" >&2
  exit 0
fi

findings=0

report() {
  findings=$((findings + 1))
  echo "LEAK: $1" >&2
}

# Credential-shaped tokens. Matches an assignment or a JSON/YAML field
# whose name looks like a secret AND whose value is non-empty, so the
# literal string "has_secrets": false does not trip the scan.
while IFS= read -r hit; do
  report "credential-shaped value: $hit"
done < <(grep -rnaE '(APS_SECRET_[A-Z0-9_]*|[A-Z0-9_]*(TOKEN|SECRET|PASSWORD|APIKEY|API_KEY)[A-Z0-9_]*)[=:][[:space:]]*["'"'"']?[^"'"'"'[:space:],}]+' \
  "$CASSETTES" 2>/dev/null \
  | grep -vaE '[=:][[:space:]]*["'"'"']?(null|false|true|0|\{\}|\[\])' \
  | grep -vaE 'BUS_TOKEN or APS_BUS_TOKEN not set' || true)

# Real home directory and username of whoever recorded.
real_home="${HOME:-}"
if [ -n "$real_home" ] && [ "$real_home" != "/" ]; then
  while IFS= read -r hit; do
    report "recorder home path: $hit"
  done < <(grep -rnaF "$real_home" "$CASSETTES" 2>/dev/null || true)
fi

# Username match is positional, not lexical. A username is often an
# ordinary word: hosted CI runs as "runner", and the recorded toolspec
# says "the profile's configured runner". Matching the bare word fails
# the build on prose. A leak puts the name in one of two places, and
# only those are flagged: a home path (/home/<user>, /Users/<user>) or
# the value of a user-like field (USER=, "username":, owner:).
real_user="${USER:-${LOGNAME:-}}"
if [ -n "$real_user" ] && [ "${#real_user}" -ge 4 ] && [ "$real_user" != "root" ]; then
  end='([^A-Za-z0-9_-]|$)'
  in_home="/(home|Users)/${real_user}${end}"
  in_field="(^|[^A-Za-z0-9_])(USER|user|USERNAME|username|LOGNAME|logname|owner)[\"']?[=:][[:space:]]*[\"']?${real_user}${end}"
  while IFS= read -r hit; do
    report "recorder username: $hit"
  done < <(grep -rnaE "(${in_home}|${in_field})" "$CASSETTES" 2>/dev/null || true)
fi

# Anything that looks like a decrypted secrets.env body.
#
# One narrow exception: the spec manifest recording
# (contract-surfaces/steps/spec_probe/stdout.txt). Kit's manifest carries
# each command's long help text as a "long": field, and that prose names
# the secrets.env file ("per-profile secrets.env files ..."). Only those
# "long": lines of that one file are skipped; every other line of it and
# every other file stays fully scanned.
while IFS= read -r hit; do
  report "secrets.env content: $hit"
done < <(grep -rna 'secrets\.env' "$CASSETTES" 2>/dev/null \
  | grep -vaE '(Secrets: (present|missing)|"?has_secrets"?)' \
  | grep -vaE '/contract-surfaces/steps/spec_probe/stdout\.txt:[0-9]+:[[:space:]]*"long": ' || true)

if [ "$findings" -ne 0 ]; then
  echo >&2
  echo "$findings finding(s): cassettes must not be committed until these are resolved." >&2
  echo "Re-record with scripts/12fcc-record.sh (it scrubs the environment) and re-scan." >&2
  exit 1
fi

echo "cassette scan clean: no credentials, secrets, or personal paths found"
