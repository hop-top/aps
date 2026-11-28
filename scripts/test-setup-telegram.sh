#!/usr/bin/env bash
# Offline tests for scripts/setup-telegram.sh (and the Telegram path of
# setup-messenger.sh) with a stub `aps` and `curl` on PATH. Asserts the aps
# calls, the stored secrets and that no secret reaches argv or output.
#
# Usage:
#   ./scripts/test-setup-telegram.sh

set -euo pipefail

# shellcheck source=test-setup-common.sh
. "$(dirname "$0")/test-setup-common.sh"
S="$ROOT_DIR/scripts/setup-telegram.sh"

TOKEN="424242:SENTINEL-tok-AbC"
WHSEC="SENTINEL-whsec-0123456789abcdef"

new_case webhook
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" TELEGRAM_WEBHOOK_SECRET_TOKEN="$WHSEC" -- \
  --yes --profile p1 --name support --opt bot_username=my_support_bot --allowed-chat=-1001 \
  --base-url https://hooks.example.com
expect_rc 0
expect_call "service add support --type uma --uma-adapter telegram.messages --profile p1 --default-action handle-telegram --reply text"
expect_call "--option bot_username=my_support_bot"
expect_call "--option receive=webhook"
expect_call "--allowed-chat -1001"
expect_call "--env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN"
expect_call "--env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN"
expect_call "service status support --base-url https://hooks.example.com"
expect_call "service test support"
expect_out "webhook URL: https://hooks.example.com/services/support/webhook"
expect_stored_value TELEGRAM_BOT_TOKEN "$TOKEN"
expect_stored_value TELEGRAM_WEBHOOK_SECRET_TOKEN "$WHSEC"
expect_call "profile secret set p1 TELEGRAM_BOT_TOKEN"
expect_no_secret "$TOKEN"
expect_no_secret "$WHSEC"
[ ! -s "$CASE/curls" ] || fail "curl called without --set-webhook"

new_case generated-secret
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" -- --yes --profile p1 --opt bot_username=my_bot
expect_rc 0
expect_call "--env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN"
gen="$(stored_value TELEGRAM_WEBHOOK_SECRET_TOKEN)"
grep -Eq '^[0-9a-f]{48}$' <<<"$gen" || fail "generated secret not 48 hex"
expect_no_secret "$gen"
expect_no_secret "$TOKEN"

new_case polling
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" -- \
  --yes --profile p1 --opt bot_username=my_bot --opt receive=polling --opt mentions_only=true
expect_rc 0
expect_call "--option receive=polling"
expect_call "--option mentions_only=true"
expect_no_call "TELEGRAM_WEBHOOK_SECRET_TOKEN"
expect_not_stored p1 TELEGRAM_WEBHOOK_SECRET_TOKEN
expect_out "receives by polling under 'aps serve'"
expect_no_out "webhook URL"
expect_no_secret "$TOKEN"

new_case bad-receive
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" -- --yes --profile p1 --opt bot_username=b --opt receive=socket
expect_rc 2
expect_no_call "service add"

new_case missing-username
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" -- --yes --profile p1
expect_rc 2
expect_out "bot_username"

new_case missing-token
run_script "$S" -- --yes --profile p1 --opt bot_username=b
expect_rc 2
expect_out "TELEGRAM_BOT_TOKEN"
expect_no_call "service add"

new_case set-webhook
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" TELEGRAM_WEBHOOK_SECRET_TOKEN="$WHSEC" -- \
  --yes --set-webhook --profile p1 --opt bot_username=my_bot --base-url https://hooks.example.com
expect_rc 0
expect_out "telegram webhook set"
[ "$(cat "$CASE/curls")" = "-sS -K -" ] || fail "curl argv: $(cat "$CASE/curls")"
grep -Fq "bot$TOKEN/setWebhook" "$CASE/curl-stdin" || fail "token not sent on stdin"
grep -Fq "secret_token=$WHSEC" "$CASE/curl-stdin" || fail "secret not sent on stdin"
grep -Fq "url=https://hooks.example.com/services/telegram-support/webhook" "$CASE/curl-stdin" || fail "webhook url not sent"
grep -Fq 'allowed_updates=[\"message\"' "$CASE/curl-stdin" || fail "allowed_updates missing"
expect_no_secret "$TOKEN"
expect_no_secret "$WHSEC"

new_case set-webhook-refused
run_script "$S" STUB_CURL_BODY='{"ok":false,"description":"bad"}' TELEGRAM_BOT_TOKEN="$TOKEN" -- \
  --yes --set-webhook --profile p1 --opt bot_username=my_bot
expect_rc 2
expect_out "refused the webhook"
expect_no_secret "$TOKEN"

new_case set-webhook-stored-secret
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" TELEGRAM_WEBHOOK_SECRET_TOKEN="$WHSEC" -- --yes --profile p1 --opt bot_username=b
expect_rc 0
run_script "$S" -- --yes --set-webhook --profile p1 --opt bot_username=b
expect_rc 2
expect_out "cannot be read back"
[ ! -s "$CASE/curls" ] || fail "curl called without values in hand"

new_case set-webhook-needs-store
run_script "$S" TELEGRAM_BOT_TOKEN="$TOKEN" -- --yes --set-webhook --no-store-secrets --profile p1 --opt bot_username=b
expect_rc 2
expect_out "profile store"

new_case interactive-polling
printf '%s\n' p1 polling my_bot "" "" "-100" "$TOKEN" "" >"$CASE/stdin"
STDIN_FILE="$CASE/stdin" run_script "$S" --
expect_rc 0
expect_call "--option bot_username=my_bot"
expect_call "--option receive=polling"
expect_call "--allowed-chat -100"
expect_call "service add telegram-support"
expect_stored_value TELEGRAM_BOT_TOKEN "$TOKEN"
expect_no_secret "$TOKEN"

new_case wrapper-help
run_script "$S" -- --help
expect_rc 0
expect_out "Usage:"
expect_no_call "service add"

finish_tests
