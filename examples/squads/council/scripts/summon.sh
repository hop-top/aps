#!/usr/bin/env bash
set -euo pipefail

SQUAD="council"
FRAME=false
RUN_ARGS=()
POSITIONAL=()

usage() {
  cat <<'EOF'
Usage: summon.sh [options] <prompt | ->

Caller-layer wrapper around `aps squad run` that optionally prepends a
blind-spot deliberation rubric (--frame) before fanning out in parallel across
all Council seats.

Options:
  --squad <id>       Squad ID to summon (default: council)
  --members <csv>    Comma-separated subset of member profile IDs
  --out <dir>        Write per-seat outputs to <dir>/<profile-id>.md
  --concurrency <n>  Max concurrent seats (default: all)
  --frame            Prepend blind-spot / critique framing to the prompt
  --dry-run          Print resolved per-seat commands without executing
  -h, --help         Show this help text

Examples:
  ./scripts/summon.sh --frame "Should we use SQLite or Postgres for a local-first CLI?"
  git diff main | ./scripts/summon.sh --frame --out ./council-review -
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --squad)
      SQUAD="${2:?--squad requires a value}"
      shift 2
      ;;
    --members|--out|--concurrency)
      RUN_ARGS+=("$1" "${2:?$1 requires a value}")
      shift 2
      ;;
    --dry-run)
      RUN_ARGS+=("--dry-run")
      shift
      ;;
    --frame)
      FRAME=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --)
      shift
      POSITIONAL+=("$@")
      break
      ;;
    -)
      POSITIONAL+=("-")
      shift
      ;;
    -*)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
    *)
      POSITIONAL+=("$1")
      shift
      ;;
  esac
done

if [[ ${#POSITIONAL[@]} -eq 0 ]]; then
  echo "Error: prompt required (pass a string or '-' to read stdin)." >&2
  usage >&2
  exit 2
fi

if [[ "${POSITIONAL[0]}" == "-" ]]; then
  PROMPT="$(cat)"
else
  PROMPT="${POSITIONAL[*]}"
fi

if [[ -z "${PROMPT}" ]]; then
  echo "Error: prompt is empty." >&2
  exit 2
fi

if [[ "${FRAME}" == "true" ]]; then
  PROMPT="You are one independent seat on a multi-model advisory council. Challenge assumptions, surface blind spots and failure modes, and propose the strongest alternative if one exists. Be direct and concise.

${PROMPT}"
fi

if ! command -v aps >/dev/null 2>&1; then
  echo "Error: 'aps' binary not found on PATH." >&2
  exit 1
fi

exec aps squad run "${SQUAD}" "${RUN_ARGS[@]}" --prompt "${PROMPT}"
