#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
EXAMPLE_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

IMPORT_ARGS=()
for arg in "$@"; do
  case "${arg}" in
    --force|--dry-run) IMPORT_ARGS+=("${arg}") ;;
    -h|--help)
      cat <<'EOF'
Usage: setup.sh [--force] [--dry-run]

Imports the Council squad and its three member profiles using `aps squad import`.

Options:
  --force     Overwrite existing Council profiles and update the council squad in place
  --dry-run   Preview planned writes without mutating the local store
  -h, --help  Show this help text
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: ${arg}" >&2
      exit 2
      ;;
  esac
done

if ! command -v aps >/dev/null 2>&1; then
  echo "Error: 'aps' binary not found on PATH." >&2
  exit 1
fi

aps squad import "${IMPORT_ARGS[@]}" "${EXAMPLE_DIR}"

cat <<'EOF'

Council ready. Next steps:
  1. Inspect:  aps squad show council && aps squad check
  2. Secrets:  Add API keys to each profile's secrets.env if your CLIs use env auth
               (ANTHROPIC_API_KEY, OPENAI_API_KEY, GEMINI_API_KEY).
  3. Summon:   aps squad run council --prompt "Review this architecture for blind spots: ..."
               or ./scripts/summon.sh --frame "Review this architecture..."
EOF
