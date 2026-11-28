# Message Service Quick Reference

Use `aps service` for new Telegram, Slack, Teams, Discord, SMS, and WhatsApp
message integrations.

## Fastest Path

> `secret:NAME` resolves `NAME` from the profile secret store, then the
> environment. See [Credential Bindings](user/messengers.md#credential-bindings).

```bash
aps service add support-bot \
  --type uma --uma-adapter telegram.messages \
  --profile my-agent \
  --option bot_username=my_support_bot \
  --allowed-chat "-1001234567890" \
  --default-action handle-message \
  --reply text \
  --env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN \
  --env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN

aps service show support-bot
aps service routes support-bot
aps service status support-bot --base-url https://hooks.example.com
aps service test support-bot
aps service start support-bot \
  --addr 127.0.0.1:8080 \
  --base-url https://hooks.example.com
```

The route is:

```text
POST /services/support-bot/webhook
```

Configure the platform or a relay to POST provider-shaped JSON to that route.
Use a public HTTPS ingress, tunnel, or relay for provider callbacks.

`aps service status support-bot --base-url https://hooks.example.com` reports
the effective provider endpoint:

```text
webhook_url: https://hooks.example.com/services/support-bot/webhook
```

Use that exact URL in provider consoles. For local development, use an HTTPS
tunnel origin as `--base-url` and re-register when the tunnel URL changes. For
production, put APS behind a reverse proxy or load balancer that terminates TLS,
forwards to the private APS listener, and preserves method, path, query string,
headers, and raw body for provider signature verification.

## Alias Reference

Message adapter aliases:

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/servicemd", "message-aliases"],
    text=True))
]]] -->
| Alias | Canonical config |
| --- | --- |
| (none) | `type: message`, `adapter: email` -- pass `--type message --adapter email` |
| `sms` | `type: message`, `adapter: sms` |
| `uma` | `type: message`, `adapter: uma` -- opt-in: provider I/O hosted by an in-process uma engine; also pass `--uma-adapter` |
| `whatsapp` | `type: message`, `adapter: whatsapp` |
<!-- [[[end]]] -->

Ticket aliases, not message aliases:

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/servicemd", "ticket-aliases"],
    text=True))
]]] -->
| Alias | Canonical config |
| --- | --- |
| `email` | `type: ticket`, `adapter: email` (mounted at `/services/<id>/ticket/email`; see [tickets](user/tickets.md)) |
| `github` | `type: ticket`, `adapter: github` |
| `gitlab` | `type: ticket`, `adapter: gitlab` |
| `jira` | `type: ticket`, `adapter: jira` |
| `linear` | `type: ticket`, `adapter: linear` |
<!-- [[[end]]] -->

Check alias resolution without writing:

```bash
aps service add demo --type sms --profile my-agent --dry-run
aps service add issue-demo --type jira --profile triage --dry-run
```

## Platform Examples

### Telegram

```bash
aps service add telegram-support \
  --type uma --uma-adapter telegram.messages \
  --profile assistant \
  --option bot_username=my_support_bot \
  --allowed-chat "-1001234567890" \
  --default-action handle-telegram \
  --reply text \
  --env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN \
  --env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN
```

The webhook secret is bound as `TELEGRAM_WEBHOOK_SECRET_TOKEN` and must be at
least 16 bytes; see [Host a Telegram Bot Through uma](user/uma-telegram.md).

### Slack

```bash
aps service add slack-support \
  --type uma --uma-adapter slack.chat \
  --profile assistant \
  --option team_id=T0123ABCD \
  --bot-user-id U012BOT \
  --allowed-channel C01ABC2DEF \
  --default-action triage \
  --reply text \
  --env SLACK_BOT_TOKEN=secret:SLACK_BOT_TOKEN \
  --env SLACK_SIGNING_SECRET=secret:SLACK_SIGNING_SECRET
```

### Teams

```bash
aps service add teams-support \
  --type uma --uma-adapter microsoft.teams \
  --profile assistant \
  --allowed-channel "19:abc123@thread.tacv2" \
  --default-action handle-teams \
  --reply text \
  --option tenant_id=f8cdef31-a31e-4b4a-93e4-5f571e91255a \
  --option service_url=https://smba.trafficmanager.net/teams/ \
  --env TEAMS_APP_ID=secret:TEAMS_APP_ID \
  --env TEAMS_APP_PASSWORD=secret:TEAMS_APP_PASSWORD
```

Register the APS webhook URL as the Azure Bot registration's messaging
endpoint. Inbound auth is the Microsoft-signed Bot Framework JWT; there is no
signing secret, and `aps service test --probe` cannot impersonate Microsoft —
verify with a real Teams message.

`service_url` is the Bot Connector URL Teams puts on activities. Bind either
`TEAMS_APP_PASSWORD` or `TEAMS_APP_CERTIFICATE` with `TEAMS_APP_PRIVATE_KEY`; see
[Microsoft Teams (`microsoft.teams`)](user/messengers.md#microsoft-teams-microsoftteams).

### Discord

```bash
aps service add discord-support \
  --type uma --uma-adapter discord.chat \
  --profile assistant \
  --option application_id=1000000000000000001 \
  --option bot_user_id=1100000000000000001 \
  --allowed-channel 1234567890123456789 \
  --default-action handle-discord \
  --reply text \
  --env DISCORD_BOT_TOKEN=secret:DISCORD_BOT_TOKEN
```

The bot reads Discord's Gateway under `aps serve`; there is no webhook to
register. See [Discord setup](DISCORD_SETUP.md).

### SMS

```bash
aps service add sms-alerts \
  --type sms \
  --profile assistant \
  --provider twilio \
  --from +15559870002 \
  --allowed-number +15551230001 \
  --default-action handle-sms \
  --reply text \
  --env TWILIO_ACCOUNT_SID=secret:TWILIO_ACCOUNT_SID \
  --env TWILIO_AUTH_TOKEN=secret:TWILIO_AUTH_TOKEN
```

### WhatsApp

```bash
aps service add wa-support \
  --type whatsapp \
  --profile assistant \
  --provider whatsapp-cloud \
  --phone-number-id 123456789012345 \
  --allowed-number +15551230001 \
  --default-action handle-whatsapp \
  --reply text \
  --env WHATSAPP_ACCESS_TOKEN=secret:WHATSAPP_ACCESS_TOKEN
```

## Test And Verify

Use these checks:

```bash
aps service show support-bot
aps service routes support-bot
aps service status support-bot --base-url https://hooks.example.com
aps service test support-bot
aps serve --addr 127.0.0.1:8080
curl -X POST http://127.0.0.1:8080/services/support-bot/webhook \
  -H 'content-type: application/json' \
  -H "x-telegram-bot-api-secret-token: $TELEGRAM_WEBHOOK_SECRET_TOKEN" \
  -d '{
    "update_id": 1000001,
    "message": {
      "message_id": 1,
      "from": {"id": 456},
      "chat": {"id": -1001234567890},
      "text": "hello"
    }
  }'
```

Provider verification challenges use the same public URL:

| Provider | What to verify |
| --- | --- |
| Telegram | `setWebhook` URL and the same secret token as `X-Telegram-Bot-Api-Secret-Token` |
| Slack | Events API URL verification and signed callback raw-body preservation |
| Twilio SMS/WhatsApp | Exact `--webhook-url` match for `X-Twilio-Signature` |
| WhatsApp Cloud | `GET` challenge with `hub.verify_token` and `hub.challenge` |

For legacy adapter devices:

```bash
aps adapter messenger test my-telegram --profile my-agent --channel "-1001234567890"
```

That command simulates the adapter-device route pipeline. It does not verify
that `aps serve` is reachable from the platform.

## Legacy Adapter Device Commands

Use this path only for subprocess devices or existing messenger link stores:

```bash
aps adapter messenger create my-telegram --type messenger --strategy subprocess
aps adapter messenger link add my-telegram \
  --profile my-agent \
  --mapping "-1001234567890=my-agent=handle-message" \
  --default-action "my-agent=default-handler"
aps adapter messenger start my-telegram
aps adapter messenger logs my-telegram -f
aps adapter messenger stop my-telegram
```

## Troubleshooting

| Problem | Check |
| --- | --- |
| Alias surprise | `aps service add <id> --type <alias> --profile <profile> --dry-run` |
| Route missing | `aps service routes <id>` and `aps serve` |
| No action execution | Confirm `--default-action` exists on the service profile |
| Platform cannot connect | Check tunnel, DNS, `--auth-token`, and bind address |
| SMS form posts fail | Convert provider form fields to JSON before POSTing to APS |

## Security Checklist

- Store real tokens in secret-backed environment variables.
- Use `aps serve --auth-token` for exposed HTTP routes.
- Validate all incoming message content in profile actions.
- Avoid logging sensitive message payloads.
- Grant platform apps minimum required permissions.
