#!/usr/bin/env bash
# Offline tests for scripts/setup-messenger.sh with a stub `aps` on PATH:
# asserts the aps calls, the profile secret store contents and that no
# secret reaches argv or output. No network, no real aps.
#
# Usage:
#   ./scripts/test-setup-messenger.sh

set -euo pipefail

# shellcheck source=test-setup-common.sh
. "$(dirname "$0")/test-setup-common.sh"
S="$ROOT_DIR/scripts/setup-messenger.sh"

SENT_A="SENTINEL-alpha-4711"
SENT_B="SENTINEL-bravo-4712"

new_case slack
run_script "$S" SLACK_BOT_TOKEN="xoxb-$SENT_A" SLACK_SIGNING_SECRET="$SENT_B" -- \
  --yes --type slack --profile p1 --name team-chat --opt team_id=T0123 --opt bot_user_id=U0BOT \
  --allowed-channel C01 --base-url https://hooks.example.com
expect_rc 0
expect_call "service add team-chat --type uma --uma-adapter slack.chat --profile p1 --default-action handle-slack --reply text"
expect_call "--allowed-channel C01"
expect_call "--option team_id=T0123"
expect_call "--bot-user-id U0BOT"
expect_call "--option receive=webhook"
expect_call "--env SLACK_BOT_TOKEN=secret:SLACK_BOT_TOKEN"
expect_call "--env SLACK_SIGNING_SECRET=secret:SLACK_SIGNING_SECRET"
expect_call "service status team-chat --base-url https://hooks.example.com"
expect_call "service test team-chat"
expect_no_call "service test team-chat --probe"
expect_out "webhook URL: https://hooks.example.com/services/team-chat/webhook"
expect_call "profile secret set p1 SLACK_BOT_TOKEN"
expect_call "profile secret set p1 SLACK_SIGNING_SECRET"
expect_stored_value SLACK_BOT_TOKEN "xoxb-$SENT_A"
expect_stored_value SLACK_SIGNING_SECRET "$SENT_B"
expect_no_secret "$SENT_A"
expect_no_secret "$SENT_B"

new_case discord-gateway
run_script "$S" DISCORD_BOT_TOKEN="$SENT_A" -- \
  --yes --type discord --profile p1 --opt application_id=1000000000000000001 \
  --opt bot_user_id=1100000000000000001 --allowed-guild 13
expect_rc 0
expect_call "--uma-adapter discord.chat"
expect_call "--option receive=gateway"
expect_call "--allowed-guild 13"
expect_call "--env DISCORD_BOT_TOKEN=secret:DISCORD_BOT_TOKEN"
expect_no_call "DISCORD_PUBLIC_KEY"
expect_out "under 'aps serve'"
expect_no_out "webhook URL"
expect_no_secret "$SENT_A"

new_case discord-interactions
run_script "$S" DISCORD_BOT_TOKEN="$SENT_A" DISCORD_PUBLIC_KEY="$SENT_B" -- \
  --yes --type discord --profile p1 --opt application_id=1 --opt bot_user_id=2 --opt receive=interactions
expect_rc 0
expect_call "--option receive=interactions"
expect_call "--env DISCORD_PUBLIC_KEY=secret:DISCORD_PUBLIC_KEY"
expect_out "webhook URL: http://127.0.0.1:8080/services/discord-support/webhook"
expect_no_secret "$SENT_B"

new_case discord-interactions-needs-key
run_script "$S" DISCORD_BOT_TOKEN="$SENT_A" -- \
  --yes --type discord --profile p1 --opt application_id=1 --opt bot_user_id=2 --opt receive=interactions
expect_rc 2
expect_out "DISCORD_PUBLIC_KEY"
expect_no_call "service add"

new_case imap
run_script "$S" IMAP_PASSWORD="$SENT_A" -- \
  --yes --type email --adapter imap.mail --profile p1 --opt address=support@example.com \
  --opt imap_host=imap.example.com --opt smtp_host=smtp.example.com --allowed-sender '*@partner.org'
expect_rc 0
expect_call "--uma-adapter imap.mail"
expect_call "--option imap_host=imap.example.com"
expect_call "--option smtp_host=smtp.example.com"
expect_call "--allowed-sender *@partner.org"
expect_call "--env IMAP_USERNAME=support@example.com"
expect_call "--env IMAP_PASSWORD=secret:IMAP_PASSWORD"
expect_no_call "--option receive"
expect_call "--default-action handle-mail"
expect_out "under 'aps serve'"
expect_stored_value IMAP_PASSWORD "$SENT_A"
expect_no_secret "$SENT_A"

new_case imap-open-sender
run_script "$S" IMAP_PASSWORD="$SENT_A" -- \
  --yes --type email --adapter imap.mail --profile p1 --opt address=a@example.com \
  --opt imap_host=i.example.com --opt smtp_host=s.example.com
expect_rc 0
expect_out "no --allowed-sender"

new_case smtp
run_script "$S" SMTP_PASSWORD="$SENT_A" -- \
  --yes --type email --adapter smtp.mail --profile p1 --opt recipients=a@example.com,b@example.com \
  --opt address=a@example.com --opt relay_host=smtp.example.com --opt username=relay-user
expect_rc 0
expect_call "--option listen=127.0.0.1:2525"
expect_call "--option recipients=a@example.com,b@example.com"
expect_call "--env SMTP_USERNAME=relay-user"
expect_call "--env SMTP_PASSWORD=secret:SMTP_PASSWORD"

new_case google
run_script "$S" GOOGLE_CLIENT_ID="cid-$SENT_A" GOOGLE_REFRESH_TOKEN="$SENT_B" -- \
  --yes --type email --adapter google.mail --profile p1
expect_rc 0
expect_call "--uma-adapter google.mail"
expect_call "--env GOOGLE_CLIENT_ID=secret:GOOGLE_CLIENT_ID"
expect_call "--env GOOGLE_REFRESH_TOKEN=secret:GOOGLE_REFRESH_TOKEN"
expect_no_call "GOOGLE_CLIENT_SECRET"
expect_not_stored p1 GOOGLE_CLIENT_SECRET
expect_no_secret "$SENT_A"
expect_no_secret "$SENT_B"

new_case microsoft
run_script "$S" MICROSOFT_CLIENT_ID=c MICROSOFT_REFRESH_TOKEN="$SENT_B" MICROSOFT_CLIENT_SECRET="$SENT_A" -- \
  --yes --type email --adapter microsoft.mail --profile p1 --opt tenant_id=contoso.example.com
expect_rc 0
expect_call "--option tenant_id=contoso.example.com"
expect_call "--env MICROSOFT_CLIENT_SECRET=secret:MICROSOFT_CLIENT_SECRET"
expect_no_secret "$SENT_A"

new_case email-needs-adapter
run_script "$S" -- --yes --type email --profile p1
expect_rc 2
expect_out "--adapter"

new_case missing-secret
run_script "$S" -- --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 2
expect_out "SLACK_BOT_TOKEN"
expect_no_call "service add"

new_case missing-option
run_script "$S" SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- --yes --type slack --profile p1 --opt bot_user_id=U1
expect_rc 2
expect_out "team_id"
expect_no_call "service add"

new_case unknown-type
run_script "$S" -- --yes --type github --profile p1
expect_rc 2
expect_no_call "service add"
run_script "$S" -- --yes --type nope --profile p1
expect_rc 2

new_case secret-from-file
printf '%s\n' "$SENT_A" >"$CASE/tok"
run_script "$S" SLACK_BOT_TOKEN_FILE="$CASE/tok" SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_stored_value SLACK_BOT_TOKEN "$SENT_A"

new_case value-intact
val="has space \"q\" \$x # $SENT_A"
run_script "$S" SLACK_BOT_TOKEN="$val" SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_stored_value SLACK_BOT_TOKEN "$val"
expect_no_secret "$SENT_A"

new_case store-reuse
run_script "$S" SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
run_script "$S" -- --yes --type slack --profile p1 --name second --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_call "service add second"
expect_out "already in the profile secret store"

new_case no-store
run_script "$S" SLACK_BOT_TOKEN="$SENT_A" -- --yes --no-store-secrets --type slack --profile p1 \
  --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_call "--env SLACK_SIGNING_SECRET=secret:SLACK_SIGNING_SECRET"
expect_no_call "profile secret set"
expect_not_stored p1 SLACK_BOT_TOKEN

new_case store-refused
run_script "$S" STUB_SECRET_FAIL=1 SLACK_BOT_TOKEN="$SENT_A" SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 2
expect_out "could not store SLACK_BOT_TOKEN"
expect_no_call "service add"
expect_no_secret "$SENT_A"

new_case profile-created
run_script "$S" STUB_PROFILE_MISSING=1 SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile fresh --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_call "profile create fresh"

new_case migrate-offer
run_script "$S" STUB_MIGRATE='[{"service":"old"}]' SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 0
expect_call "migrate services --dry-run"
expect_no_call "migrate services --backup"
expect_out "aps migrate services --backup"
run_script "$S" STUB_MIGRATE='[{"service":"old"}]' SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --migrate --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_call "migrate services --backup"

new_case migrate-none
run_script "$S" SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_no_call "migrate services --backup"
expect_no_out "retired adapter"

new_case failures
run_script "$S" STUB_ADD_FAIL=1 SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 2
expect_no_call "service status"
run_script "$S" STUB_TEST_FAIL=1 SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --type slack --profile p1 --opt team_id=T1 --opt bot_user_id=U1
expect_rc 2
expect_out "failed validation"

new_case force-and-equals
run_script "$S" SLACK_BOT_TOKEN=a SLACK_SIGNING_SECRET=b -- \
  --yes --force --type=slack --profile=p1 --name=x --opt=team_id=T1 --opt=bot_user_id=U1
expect_rc 0
expect_call "service add x --type uma --uma-adapter slack.chat --profile p1"
expect_call "--force"

new_case interactive
printf '%s\n' p1 T0123 "" U0BOT C01 "xoxb-$SENT_A" "$SENT_B" "" "" >"$CASE/stdin"
STDIN_FILE="$CASE/stdin" run_script "$S" -- --type slack
expect_rc 0
expect_call "--option team_id=T0123"
expect_call "--allowed-channel C01"
expect_call "service add slack-support"
expect_stored_value SLACK_BOT_TOKEN "xoxb-$SENT_A"
expect_stored_value SLACK_SIGNING_SECRET "$SENT_B"
expect_no_secret "$SENT_A"
expect_no_secret "$SENT_B"

new_case help
run_script "$S" -- --help
expect_rc 0
expect_out "Usage:"
expect_no_call "service add"

finish_tests
