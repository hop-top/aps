#!/usr/bin/env bash
# Set up a uma-hosted Telegram bot service (telegram.messages).
#
# Shortcut for `setup-messenger.sh --type telegram`; every option of that
# script applies (--profile, --opt bot_username=..., --opt receive=polling,
# --allowed-chat, --set-webhook, --yes, ...). Run it with --help for the list.
#
# Usage:
#   ./scripts/setup-telegram.sh
#   ./scripts/setup-telegram.sh --yes --profile my-agent --opt bot_username=my_bot

set -euo pipefail

exec bash "$(dirname "$0")/setup-messenger.sh" --type telegram "$@"
