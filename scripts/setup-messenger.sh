#!/usr/bin/env bash
# Set up a uma-hosted message service: Telegram, Slack, Discord or mail.
#
# Prompts for the required options and bindings, stores secrets in the
# profile's secret store as secret:NAME references, runs `aps service add`,
# checks the service and prints the webhook URL (or says that `aps serve`
# runs the receiver).
#
# Secrets are read without echo from the terminal, or from the environment
# variable NAME / the file named by NAME_FILE (non-interactive). They are
# stored with `aps profile secret set` (value on stdin): never on a command
# line, in a log or on the terminal.
#
# Usage:
#   ./scripts/setup-messenger.sh                        # interactive
#   ./scripts/setup-messenger.sh --type telegram --yes \
#     --profile my-agent --opt bot_username=my_bot
#   ./scripts/setup-messenger.sh --help

set -euo pipefail

TYPE=""          # telegram | slack | discord | email
ADAPTER=""       # uma adapter (email: chosen with --adapter)
SERVICE=""
PROFILE=""
ACTION=""
REPLY="text"
BASE_URL=""
YES=false
FORCE=false
START=false
MIGRATE=false
NO_STORE=false
SET_WEBHOOK=false
OPTS=()          # key=value, from --opt
ALLOWED=()       # flag value pairs, from --allowed-*
SVC_ARGS=()      # built for `aps service add`
KIND=""          # webhook | serve
SERVE_MODE=""
TG_TOKEN=""      # this run's Telegram values, for --set-webhook only
TG_WHSEC=""

die() {
  echo "error: $*" >&2
  exit 2
}

info() { echo "==> $*"; }

usage() {
  cat <<'EOF'
setup-messenger.sh: set up a uma-hosted message service

Usage: setup-messenger.sh [--type TYPE] [options]

Types:
  telegram   telegram.messages   webhook (default) or polling
  slack      slack.chat          webhook (Events API)
  discord    discord.chat        gateway (default) or interactions
  email      imap.mail | smtp.mail | google.mail | microsoft.mail
             (chosen with --adapter; mail is received under `aps serve`)

Options:
  --type TYPE            Provider (prompted when omitted)
  --adapter ADAPTER      email only: imap.mail, smtp.mail, google.mail, microsoft.mail
  --profile ID           Profile that owns the service (created when missing)
  --name ID              Service id (default <provider>-support)
  --action NAME          Default profile action (default handle-<provider>)
  --reply MODE           text (default), none, auto, ...
  --opt KEY=VALUE        Service option, repeatable (bot_username, team_id,
                         bot_user_id, application_id, receive, address,
                         imap_host, smtp_host, ...)
  --allowed-chat ID      Allowlists, repeatable: --allowed-chat, --allowed-channel,
  --allowed-guild ID     --allowed-guild, --allowed-sender
  --base-url URL         Public base URL for the webhook (default http://127.0.0.1:8080)
  --force                Overwrite an existing service with the same id
  --no-store-secrets     Do not store secrets; bind secret:NAME only (secrets
                         are managed elsewhere or come from the environment)
  --set-webhook          telegram webhook mode: register the webhook at Telegram
  --migrate              Run `aps migrate services --backup` when a service uses
                         a retired adapter (otherwise it is only offered)
  --start                Start the server (`aps service start` / `aps serve`)
  --yes, -y              Non-interactive: never prompt; missing required values fail
  --help, -h             This help

Secrets (environment variable NAME, or NAME_FILE naming a file):
  telegram   TELEGRAM_BOT_TOKEN, TELEGRAM_WEBHOOK_SECRET_TOKEN (generated if unset)
  slack      SLACK_BOT_TOKEN, SLACK_SIGNING_SECRET
  discord    DISCORD_BOT_TOKEN; DISCORD_PUBLIC_KEY (interactions)
  imap.mail  IMAP_PASSWORD (username: --opt username=...)
  smtp.mail  SMTP_PASSWORD (username: --opt username=...)
  google.mail     GOOGLE_CLIENT_ID, GOOGLE_REFRESH_TOKEN, GOOGLE_CLIENT_SECRET (optional)
  microsoft.mail  MICROSOFT_CLIENT_ID, MICROSOFT_REFRESH_TOKEN, MICROSOFT_CLIENT_SECRET (optional)

Docs: docs/user/uma-telegram.md, docs/user/messengers.md, docs/DISCORD_SETUP.md,
docs/user/uma-mail.md
EOF
}

# ---- input helpers --------------------------------------------------------

# prompt VAR LABEL [DEFAULT]: ask on stderr; empty answer takes DEFAULT.
prompt() {
  local _pv="$1" _pl="$2" _pd="${3:-}" _pa=""
  if [ -n "$_pd" ]; then
    printf '%s [%s]: ' "$_pl" "$_pd" >&2
  else
    printf '%s: ' "$_pl" >&2
  fi
  read -r _pa || _pa=""
  [ -n "$_pa" ] || _pa="$_pd"
  printf -v "$_pv" '%s' "$_pa"
}

confirm() {
  local ans=""
  [ "$YES" = true ] && return 0
  printf '%s [y/N]: ' "$1" >&2
  read -r ans || ans=""
  case "$ans" in [Yy]*) return 0 ;; *) return 1 ;; esac
}

# ask VAR LABEL [DEFAULT]: keep a preset value; else prompt (or default/fail with --yes).
ask() {
  local var="$1" label="$2" def="${3:-}"
  [ -z "${!var:-}" ] || return 0
  if [ "$YES" = true ]; then
    [ -n "$def" ] || die "missing $label"
    printf -v "$var" '%s' "$def"
    return 0
  fi
  prompt "$var" "$label" "$def"
  [ -n "${!var:-}" ] || die "missing $label"
}

opt_get() {
  local o
  [ "${#OPTS[@]}" -gt 0 ] || return 0
  for o in "${OPTS[@]}"; do
    case "$o" in "$1="*) printf '%s' "${o#*=}"; return 0 ;; esac
  done
  return 0
}

add_opt() { SVC_ARGS+=(--option "$1=$2"); }

# opt KEY LABEL required|optional [DEFAULT]: --opt value, else prompt/default.
opt() {
  local key="$1" label="$2" req="$3" def="${4:-}" val
  val="$(opt_get "$key")"
  if [ -z "$val" ]; then
    if [ "$YES" = true ]; then
      val="$def"
    else
      prompt val "$label" "$def"
    fi
  fi
  if [ -z "$val" ] && [ "$req" = required ]; then
    die "missing option $key ($label); pass --opt $key=VALUE"
  fi
  if [ -n "$val" ]; then add_opt "$key" "$val"; fi
  return 0
}

has_allowed() {
  local i=0
  while [ "$i" -lt "${#ALLOWED[@]}" ]; do
    [ "${ALLOWED[$i]}" = "$1" ] && return 0
    i=$((i + 2))
  done
  return 1
}

# allow FLAG LABEL: prompt for a comma separated allowlist unless given.
allow() {
  local flag="$1" label="$2" ans="" part
  has_allowed "$flag" && return 0
  [ "$YES" = true ] && return 0
  prompt ans "$label (comma separated, empty = any)"
  local IFS=,
  for part in $ans; do
    [ -n "$part" ] && ALLOWED+=("$flag" "$part")
  done
  return 0
}

# ---- secret store ---------------------------------------------------------
# Secrets are written by `aps profile secret set` (value on stdin), which
# owns the format and the configured backend.

# store_has NAME: NAME is already in the profile's secret store.
store_has() {
  local names
  names="$(aps profile secret list "$PROFILE" 2>/dev/null)" || return 1
  grep -qx -- "$1" <<<"$names"
}

store_put() {
  printf '%s' "$2" | aps profile secret set "$PROFILE" "$1" >/dev/null ||
    die "could not store $1 in profile $PROFILE"
}

gen_secret() {
  # 48 hex characters from the OS random source; no early-exit reader.
  dd if=/dev/urandom bs=24 count=1 2>/dev/null | od -An -tx1 | tr -d ' \n'
}

# secret NAME required|optional|generate: bind NAME=secret:NAME and store the value.
secret() {
  local name="$1" mode="$2" val="" file_var="${1}_FILE"
  if [ -n "${!name:-}" ]; then
    val="${!name}"
  elif [ -n "${!file_var:-}" ]; then
    [ -r "${!file_var}" ] || die "$file_var is not a readable file"
    val="$(cat "${!file_var}")"
  fi
  if [ "$NO_STORE" = true ]; then
    SVC_ARGS+=(--env "$name=secret:$name")
    return 0
  fi
  if [ -z "$val" ] && store_has "$name"; then
    info "$name already in the profile secret store; keeping it"
  elif [ -z "$val" ] && [ "$mode" = generate ]; then
    val="$(gen_secret)"
  elif [ -z "$val" ]; then
    if [ "$YES" = true ]; then
      [ "$mode" = optional ] && return 0
      die "missing secret $name: set \$$name or \$$file_var"
    fi
    printf '%s (hidden): ' "$name" >&2
    read -rs val || val=""
    printf '\n' >&2
    if [ -z "$val" ]; then
      [ "$mode" = optional ] && return 0
      die "missing secret $name"
    fi
  fi
  if [ -n "$val" ]; then
    store_put "$name" "$val"
    # Kept in memory only for --set-webhook.
    case "$name" in
      TELEGRAM_BOT_TOKEN) TG_TOKEN="$val" ;;
      TELEGRAM_WEBHOOK_SECRET_TOKEN) TG_WHSEC="$val" ;;
    esac
  fi
  val=""
  SVC_ARGS+=(--env "$name=secret:$name")
}

# ---- providers ------------------------------------------------------------

p_telegram() {
  ADAPTER=telegram.messages
  local mode
  mode="$(opt_get receive)"
  if [ -z "$mode" ]; then
    if [ "$YES" = true ]; then mode=webhook; else prompt mode "Receive mode (webhook|polling)" webhook; fi
  fi
  case "$mode" in webhook | polling) ;; *) die "receive must be webhook or polling" ;; esac
  opt bot_username "Bot username (no @, ends in bot)" required
  opt bot_id "Bot user id (optional; read from the token)" optional
  opt mentions_only "Run in groups only on mentions (true|false)" optional
  add_opt receive "$mode"
  allow --allowed-chat "Allowed chat IDs"
  secret TELEGRAM_BOT_TOKEN required
  if [ "$mode" = webhook ]; then
    secret TELEGRAM_WEBHOOK_SECRET_TOKEN generate
    KIND=webhook
  else
    KIND=serve
    SERVE_MODE=polling
  fi
}

p_slack() {
  ADAPTER=slack.chat
  opt team_id "Slack workspace ID (T...)" required
  opt app_id "Slack app ID (A..., optional)" optional
  local bot
  bot="$(opt_get bot_user_id)"
  ask bot "Bot user ID (U...)"
  SVC_ARGS+=(--bot-user-id "$bot")
  add_opt receive webhook
  allow --allowed-channel "Allowed channel IDs"
  secret SLACK_BOT_TOKEN required
  secret SLACK_SIGNING_SECRET required
  KIND=webhook
}

p_discord() {
  ADAPTER=discord.chat
  local mode
  mode="$(opt_get receive)"
  if [ -z "$mode" ]; then
    if [ "$YES" = true ]; then mode=gateway; else prompt mode "Receive mode (gateway|interactions)" gateway; fi
  fi
  case "$mode" in gateway | interactions) ;; *) die "receive must be gateway or interactions" ;; esac
  opt application_id "Application ID" required
  opt bot_user_id "Bot user ID" required
  add_opt receive "$mode"
  allow --allowed-guild "Allowed guild IDs"
  allow --allowed-channel "Allowed channel IDs"
  secret DISCORD_BOT_TOKEN required
  if [ "$mode" = interactions ]; then
    secret DISCORD_PUBLIC_KEY required
    KIND=webhook
  else
    KIND=serve
    SERVE_MODE=gateway
  fi
}

# literal NAME VALUE: a non-secret binding (a username).
literal() { SVC_ARGS+=(--env "$1=$2"); }

p_email() {
  if [ -z "$ADAPTER" ]; then
    if [ "$YES" = true ]; then die "email needs --adapter (imap.mail, smtp.mail, google.mail, microsoft.mail)"; fi
    prompt ADAPTER "Mail adapter (imap.mail|smtp.mail|google.mail|microsoft.mail)" imap.mail
  fi
  local user
  case "$ADAPTER" in
    imap.mail)
      opt address "Mailbox address" required
      opt imap_host "IMAP host" required
      opt smtp_host "SMTP submission host" required
      opt imap_security "IMAP security (tls|starttls|plain)" optional
      opt smtp_security "SMTP security (tls|starttls|plain)" optional
      user="$(opt_get username)"
      [ -n "$user" ] || user="$(opt_get address)"
      literal IMAP_USERNAME "$user"
      secret IMAP_PASSWORD required
      ;;
    smtp.mail)
      opt listen "Listener host:port (loopback)" required 127.0.0.1:2525
      opt recipients "Recipient addresses (comma separated)" required
      opt address "Reply-from address" required
      opt relay_host "Relay host" required
      user="$(opt_get username)"
      [ -n "$user" ] || user="$(opt_get address)"
      literal SMTP_USERNAME "$user"
      secret SMTP_PASSWORD required
      ;;
    google.mail)
      opt address "Mailbox address (optional)" optional
      secret GOOGLE_CLIENT_ID required
      secret GOOGLE_CLIENT_SECRET optional
      secret GOOGLE_REFRESH_TOKEN required
      ;;
    microsoft.mail)
      opt tenant_id "Tenant ID or domain" required
      opt mailbox "Mailbox (optional; signed-in user by default)" optional
      secret MICROSOFT_CLIENT_ID required
      secret MICROSOFT_CLIENT_SECRET optional
      secret MICROSOFT_REFRESH_TOKEN required
      ;;
    *) die "unknown mail adapter: $ADAPTER" ;;
  esac
  allow --allowed-sender "Allowed senders (address or *@domain)"
  if [ "$YES" = true ] && ! has_allowed --allowed-sender; then
    echo "warning: no --allowed-sender: mail from anyone runs the action" >&2
  fi
  KIND=serve
  SERVE_MODE=mailbox
}

# ---- steps ----------------------------------------------------------------

offer_migration() {
  local plan
  plan="$(aps migrate services --dry-run --format json 2>/dev/null || true)"
  plan="${plan//[[:space:]]/}"
  case "$plan" in "" | "[]" | "null") return 0 ;; esac
  info "services on a retired adapter exist:"
  aps migrate services --dry-run || true
  if [ "$MIGRATE" = true ] || { [ "$YES" != true ] && confirm "Run 'aps migrate services --backup' now?"; }; then
    aps migrate services --backup
  else
    echo "    run: aps migrate services --backup" >&2
  fi
}

ensure_profile() {
  if aps profile show "$PROFILE" >/dev/null 2>&1; then return 0; fi
  confirm "Profile '$PROFILE' does not exist. Create it?" || die "profile $PROFILE missing"
  aps profile create "$PROFILE" >/dev/null
  info "profile $PROFILE created"
}

set_telegram_webhook() {
  local tok="$TG_TOKEN" sec="$TG_WHSEC" url="$1" resp
  [ "$NO_STORE" = false ] || die "--set-webhook needs the secrets stored in the profile store"
  [ -n "$tok" ] && [ -n "$sec" ] ||
    die "--set-webhook needs TELEGRAM_BOT_TOKEN and TELEGRAM_WEBHOOK_SECRET_TOKEN in this run's environment (a stored secret cannot be read back)"
  # Token and secret travel on stdin (curl -K -), never in argv.
  resp="$(printf 'url = "https://api.telegram.org/bot%s/setWebhook"\ndata-urlencode = "url=%s"\ndata-urlencode = "secret_token=%s"\ndata-urlencode = "allowed_updates=[\\"message\\",\\"edited_message\\",\\"channel_post\\",\\"edited_channel_post\\",\\"message_reaction\\",\\"callback_query\\"]"\n' \
    "$tok" "$url" "$sec" | curl -sS -K -)" || die "setWebhook request failed"
  tok=""
  sec=""
  case "$resp" in *'"ok":true'*) info "telegram webhook set" ;; *) die "telegram refused the webhook: ${resp:0:200}" ;; esac
}

finish() {
  local webhook="${BASE_URL%/}/services/$SERVICE/webhook"
  echo
  if [ "$KIND" = webhook ]; then
    info "webhook URL: $webhook"
    case "$ADAPTER" in
      telegram.messages)
        if [ "$SET_WEBHOOK" = true ]; then
          set_telegram_webhook "$webhook"
        else
          echo "    set it at Telegram (setWebhook) with the stored secret token; or re-run with --set-webhook"
        fi ;;
      slack.chat) echo "    set it as the Events API request URL of the Slack app" ;;
      discord.chat) echo "    set it as the Interactions Endpoint URL of the Discord application" ;;
    esac
    echo "    the service starts on its first request; foreground: aps service start $SERVICE --base-url $BASE_URL"
  else
    info "no webhook: $SERVICE receives by $SERVE_MODE under 'aps serve'"
    echo "    run: aps serve"
  fi
  echo "    the default action '$ACTION' must exist on profile '$PROFILE' (aps action list $PROFILE)"
  if [ "$START" = true ]; then
    if [ "$KIND" = webhook ]; then exec aps service start "$SERVICE" --base-url "$BASE_URL"; fi
    exec aps serve
  fi
}

main() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --*=*) set -- "${1%%=*}" "${1#*=}" "${@:2}" ;;
    esac
    case "$1" in
      --type | --adapter | --profile | --name | --action | --reply | --opt | --base-url | \
        --allowed-chat | --allowed-channel | --allowed-guild | --allowed-sender)
        [ $# -ge 2 ] || die "$1 needs a value"
        case "$1" in
          --type) TYPE="$2" ;;
          --adapter) ADAPTER="$2" ;;
          --profile) PROFILE="$2" ;;
          --name) SERVICE="$2" ;;
          --action) ACTION="$2" ;;
          --reply) REPLY="$2" ;;
          --base-url) BASE_URL="$2" ;;
          --opt)
            case "$2" in *=*) OPTS+=("$2") ;; *) die "--opt needs KEY=VALUE" ;; esac ;;
          *) ALLOWED+=("$1" "$2") ;;
        esac
        shift 2 ;;
      --yes | -y) YES=true; shift ;;
      --force) FORCE=true; shift ;;
      --start) START=true; shift ;;
      --migrate) MIGRATE=true; shift ;;
      --no-store-secrets) NO_STORE=true; shift ;;
      --set-webhook) SET_WEBHOOK=true; shift ;;
      --help | -h) usage; exit 0 ;;
      *) usage >&2; die "unknown option: $1" ;;
    esac
  done

  command -v aps >/dev/null 2>&1 || die "aps not found on PATH"

  [ -n "$TYPE" ] || ask TYPE "Provider (telegram|slack|discord|email)"
  case "$TYPE" in
    telegram | slack | discord | email) ;;
    github | teams | sms | whatsapp) die "no setup for '$TYPE' here; see docs/user/messengers.md" ;;
    *) die "unknown type '$TYPE' (telegram, slack, discord, email)" ;;
  esac

  offer_migration

  if [ -z "$PROFILE" ] && [ "$YES" != true ]; then aps profile list || true; fi
  ask PROFILE "Profile ID"
  ensure_profile

  case "$TYPE" in
    telegram) p_telegram ;;
    slack) p_slack ;;
    discord) p_discord ;;
    email) p_email ;;
  esac

  ask SERVICE "Service ID" "${ADAPTER%%.*}-support"
  if [ -z "$ACTION" ]; then
    if [ "$TYPE" = email ]; then ACTION=handle-mail; else ACTION="handle-$TYPE"; fi
  fi
  if [ -z "$BASE_URL" ]; then
    BASE_URL="http://127.0.0.1:8080"
    if [ "$KIND" = webhook ] && [ "$YES" != true ]; then prompt BASE_URL "Public base URL" "$BASE_URL"; fi
  fi

  local args
  args=(service add "$SERVICE" --type uma --uma-adapter "$ADAPTER" --profile "$PROFILE"
    --default-action "$ACTION" --reply "$REPLY")
  [ "$FORCE" = false ] || args+=(--force)
  if [ "${#ALLOWED[@]}" -gt 0 ]; then args+=("${ALLOWED[@]}"); fi
  if [ "${#SVC_ARGS[@]}" -gt 0 ]; then args+=("${SVC_ARGS[@]}"); fi

  info "aps service add $SERVICE ($ADAPTER)"
  aps "${args[@]}" || die "aps service add failed (existing service? use --force)"
  aps service status "$SERVICE" --base-url "$BASE_URL"
  aps service test "$SERVICE" --base-url "$BASE_URL" || die "service $SERVICE failed validation"
  finish
}

main "$@"
