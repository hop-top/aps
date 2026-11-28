# Messenger Integration

APS message services receive chat-like platform payloads and route them to
profile actions.

## Supported Message Adapters

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/messengermd", "user-support"],
    text=True))
]]] -->
| Adapter alias | Channel ID format | Typical token source | Current support |
| --- | --- | --- | --- |
| `--type message --adapter email` | Mailbox name or email address (e.g., inbox, work@co.com) | your email bridge (IMAP poller, MTA hook) | JSON relay route through `aps serve` |
| `sms` | Phone number receiving SMS (e.g., +15551234567) | SMS provider such as Twilio | JSON relay route through `aps serve` |
| `whatsapp` | WhatsApp phone number ID or receiving number (e.g., 123456789012345) | WhatsApp Cloud API or Twilio | JSON webhook/relay route through `aps serve` |
<!-- [[[end]]] -->

`github`, `gitlab`, `jira`, and `linear` are ticket service aliases,
not message aliases; they mount at `/services/<id>/ticket/<adapter>` — see
[Ticket services](tickets.md). The email message adapter is addressed in
canonical form.

## Credential Bindings

`--env KEY=VALUE` binds a credential. `VALUE` is either a literal or a
reference:

| Form | Meaning |
| --- | --- |
| `--env SLACK_BOT_TOKEN=xoxb-abc123` | Literal. Stored verbatim in the service config. |
| `--env SLACK_BOT_TOKEN=secret:slack_bot` | Reference to the secret named `slack_bot`. |

A `secret:NAME` reference is resolved when the credential is used, in order:

1. the profile secret store, whose backend is set by `secrets.backend` in
   config (see below);
2. the process environment variable `NAME`.

### Secret Store Backends

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/configmd", "secret-backends"],
    text=True))
]]] -->
| `secrets.backend` | Where secrets live | Required config |
| --- | --- | --- |
| `file` (default) | the profile's `secrets.env`, mode 0600 | — |
| `env` | `APS_SECRET_<NAME>` in the environment | `prefix` to override `APS_SECRET_` |
| `keyring` | OS keychain | `service` (defaults to `aps/<profile>`) |
| `onepassword` | 1Password, via the `op` CLI or Connect | `vault`; plus `connect_url` + `token` for Connect |
| `openbao` † | OpenBao / Vault KV v2 | `addr`, `token`; `mount` defaults to `secret` |
| `infisical` | Infisical | `addr`, `project`, `env`, `token` |
| `ghsecrets` | GitHub Actions secrets | `repo` (defaults to the current repo) |
<!-- [[[end]]] -->

† `openbao` is opt-in: it pulls the Vault API client and ~17 transitive
modules, so the stock `aps` binary omits it entirely. Selecting it in a build
that lacks it reports how to enable it rather than failing obscurely.

Releases ship a separate `aps-vault` archive with the backend compiled in —
same CLI, same version, plus `openbao`. Download that instead of `aps`, or
build from source:

```bash
go build -tags openbao ./cmd/aps
```

Backend credentials should not be written into the config file: set
`token_env` to the name of an environment variable holding the token instead,
and it is read at open time.

```yaml
secrets:
  backend: onepassword
  vault: Engineering
```

If neither resolves, the credential is empty and the request fails. It does
**not** fall back to an environment variable named after the binding key —
a reference resolves only the name it declares, so a missing secret can never
silently authenticate with an unrelated ambient variable.

Prefer `secret:NAME` over literals: literals are written into the service
config file in plaintext.

### When The Store Is Unavailable

The store is read once per profile and the result held for the lifetime of the
process, so an inbound message does not re-read the backend — a `keyring`
profile prompts the OS keychain once, not once per message. To pick up a
secret you have just changed, restart the service.

A **failed** read is not cached. If the backend is unreachable at the first
lookup — vault down, keyring locked, `secrets.env` not yet written — the next
lookup retries, so a service recovers on its own once the store comes back
without needing a restart. While the store is down, `secret:` references
resolve to nothing and requests fail rather than falling back.

Each failing profile logs at most one warning per minute:

```
WARN reading profile secrets failed; will retry profile=my-agent error=...
```

A single line does not mean a single failed request — it is throttled. Once
the store recovers, a later outage warns again immediately.

## Create A Message Service

```bash
aps profile create my-agent

aps service add support-bot \
  --type uma --uma-adapter telegram.messages \
  --profile my-agent \
  --option bot_username=my_support_bot \
  --allowed-chat "-1001234567890" \
  --default-action handle-telegram \
  --reply text \
  --env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN \
  --env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN

aps service show support-bot
aps service routes support-bot
aps service status support-bot --base-url https://hooks.example.com
aps service test support-bot
```

`--type uma` resolves through kit aliasing to:

```text
type: message
adapter: uma
```

and `--uma-adapter` picks the provider. An alias such as `--type sms` resolves
the same way; use the canonical form when you want to be explicit:

```bash
aps service add alerts \
  --type message \
  --adapter sms \
  --profile my-agent \
  --provider generic \
  --from +15550100002 \
  --default-action handle-sms
```

`aps service add` validates the assembled config before anything is written.
An invalid config (for example `--type sms` without `--provider`/`--from`)
prints `config_valid: false` plus each `config_issue:` line, exits 1, and
leaves nothing on disk -- no service file, no webhook route. Re-adding an ID
that already exists is refused; pass `--force` to overwrite the stored record
deliberately. `--dry-run` prints the same resolution and validation report
without writing.

## Run The Route

Start the APS HTTP server:

```bash
aps serve --addr 127.0.0.1:8080 --auth-token "$APS_SERVICE_TOKEN"
```

The route printed by `aps service routes support-bot` is mounted at:

```text
POST /services/support-bot/webhook
```

Configure the platform, an ingress gateway, or a small relay to POST
provider-shaped JSON to that URL. `aps service add` records APS service
configuration; it does not create a chat app or gateway client,
Twilio webhook, or public tunnel for you.

For provider setup, run status with the public origin:

```bash
aps service status support-bot --base-url https://hooks.example.com
```

The `webhook_url` line is the effective public endpoint:

```text
webhook_url: https://hooks.example.com/services/support-bot/webhook
```

Use a temporary HTTPS tunnel for local development and register the printed URL
with the provider. For production, use a stable DNS name with a reverse proxy or
load balancer that terminates TLS and forwards to APS on a private address. The
proxy must preserve method, path, query string, headers, and raw body so Slack,
Twilio, and WhatsApp signature checks continue to match provider input.

## Examples

### Slack

```bash
aps service add team-chat \
  --type uma --uma-adapter slack.chat \
  --profile assistant \
  --option team_id=T0123ABCD \
  --bot-user-id U0BOT0001 \
  --allowed-channel C01ABC2DEF \
  --default-action triage \
  --reply text \
  --env SLACK_BOT_TOKEN=secret:SLACK_BOT_TOKEN \
  --env SLACK_SIGNING_SECRET=secret:SLACK_SIGNING_SECRET
```

See [Slack workspace chat](#slack-workspace-chat-slackchat).

### Teams

```bash
aps service add teams-chat \
  --type uma --uma-adapter microsoft.teams \
  --profile assistant \
  --allowed-channel "19:abc123@thread.tacv2" \
  --default-action triage \
  --reply text \
  --option tenant_id=f8cdef31-a31e-4b4a-93e4-5f571e91255a \
  --option service_url=https://smba.trafficmanager.net/teams/ \
  --env TEAMS_APP_ID=secret:TEAMS_APP_ID \
  --env TEAMS_APP_PASSWORD=secret:TEAMS_APP_PASSWORD
```

Inbound requests are authenticated by the Microsoft-signed Bot Framework JWT
in the `Authorization` header; there is no signing secret to configure.
`aps service test --probe` cannot mint that JWT, so verify Teams services
with a real message from the installed app. See
[Microsoft Teams](#microsoft-teams-microsoftteams).

### Discord

Discord is hosted through uma: `--type uma --uma-adapter discord.chat`. See
[Discord setup](../DISCORD_SETUP.md). Messages of other bots follow the
[agent message policy](../dev/configuration.md#agent-messages).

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
  --verify-token-env WHATSAPP_VERIFY_TOKEN \
  --signing-secret-env WHATSAPP_APP_SECRET \
  --default-action handle-whatsapp \
  --reply text \
  --env WHATSAPP_ACCESS_TOKEN=secret:WHATSAPP_ACCESS_TOKEN \
  --env WHATSAPP_VERIFY_TOKEN=secret:WHATSAPP_VERIFY_TOKEN \
  --env WHATSAPP_APP_SECRET=secret:WHATSAPP_APP_SECRET
```

WhatsApp Cloud uses the same service URL for webhook verification and message
POSTs. APS validates `hub.verify_token`, echoes `hub.challenge`, validates
`X-Hub-Signature-256` when an app secret is configured, enforces
`--phone-number-id`, and routes only configured `--allowed-number` senders.

For Twilio WhatsApp, use `--provider twilio`, `--from whatsapp:+1555...`,
`--webhook-url` matching the Twilio console URL, and the Twilio account SID/auth
token env bindings. Twilio form posts and JSON-style relays are both accepted.

### uma-Hosted Providers (opt-in)

`--type uma` opts one SMS, WhatsApp or email-relay service into provider I/O
hosted by an in-process uma engine instead of the aps-native
provider. The aps-native `--type sms`, `--type whatsapp` and email adapter stay
the default; nothing changes for services that do not ask for uma. Profiles, actions,
routing (`--default-action`, `--route-table`) and reply policy (`--reply`)
work as for any message service. `--uma-adapter` picks the uma adapter. The four mail adapters read a mailbox or listen for mail under `aps serve`, with no webhook; they are configured in [Mail through uma](uma-mail.md):

| `--uma-adapter` | Provider | Required options | Required `--env` bindings |
| --- | --- | --- | --- |
| `twilio.sms` | Twilio SMS and MMS | `--from`, `--webhook-url` | `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN` |
| `twilio.whatsapp` | Twilio WhatsApp | `--from` (no `whatsapp:` prefix), `--webhook-url` | `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN` |
| `meta.whatsapp` | WhatsApp Cloud API | `--phone-number-id` | `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_APP_SECRET`; `WHATSAPP_VERIFY_TOKEN` for webhook verification |
| `microsoft.teams` | Microsoft Teams bot | `--option tenant_id`, `--option service_url` | `TEAMS_APP_ID`; `TEAMS_APP_PASSWORD`, or `TEAMS_APP_CERTIFICATE` with `TEAMS_APP_PRIVATE_KEY` |
| `relay.messages` | Your own SMS or WhatsApp gateway | `--option medium=sms` or `whatsapp`, `--from`, `--option callback_url` (unless `--reply none`), webhook auth | The webhook secret's binding, `RELAY_CALLBACK_TOKEN` |
| `http.mail` | Your own email relay, receive only | `--option recipients`, webhook auth | The webhook secret's binding |
| `imap.mail` | An IMAP mailbox, answered over SMTP submission | `--option address`, `imap_host`, `smtp_host` | A password, a client certificate or an OAuth2 refresh token: [Mail through uma](uma-mail.md) |
| `smtp.mail` | An inbound SMTP listener, answered through a relay | `--option listen`, `recipients`, `address`, `relay_host` | The relay's credential: [Mail through uma](uma-mail.md) |
| `google.mail` | A Gmail mailbox, Gmail API | none | `GOOGLE_CLIENT_ID`, `GOOGLE_REFRESH_TOKEN`; `GOOGLE_CLIENT_SECRET` |
| `microsoft.mail` | A Microsoft 365 or Outlook.com mailbox, Graph | `--option tenant_id` | `MICROSOFT_CLIENT_ID`, `MICROSOFT_REFRESH_TOKEN`; `MICROSOFT_CLIENT_SECRET` |
| `slack.chat` | Slack workspace chat, Events API | `--option team_id`, `--bot-user-id` | `SLACK_BOT_TOKEN`, `SLACK_SIGNING_SECRET` |
| `discord.chat` | Discord bot, Gateway or Interactions Endpoint ([guide](../DISCORD_SETUP.md)) | `--option application_id`, `--option bot_user_id` | `DISCORD_BOT_TOKEN`; `DISCORD_PUBLIC_KEY` for `receive=interactions` |

```bash
aps service add sms-uma \
  --type uma \
  --uma-adapter twilio.sms \
  --profile assistant \
  --from +15559870002 \
  --webhook-url https://hooks.example.com/twilio/sms \
  --allowed-number +15551230001 \
  --default-action handle-sms \
  --reply text \
  --env TWILIO_ACCOUNT_SID=secret:TWILIO_ACCOUNT_SID \
  --env TWILIO_AUTH_TOKEN=secret:TWILIO_AUTH_TOKEN
```

Credentials use the same `--env NAME=secret:NAME` bindings as every other
service: a reference resolves against the profile secret store, then the
environment, on each request. A reference that resolves to nothing denies the
request; it never falls back to an unrelated variable.

#### Cutover: the webhook URL does not change

A uma service answers at the route the native service had:
`POST /services/<service-id>/webhook` on `aps serve` (or `aps service start`).
Keep the service id and the URL configured at the provider stays valid, so
cutover is a service change, not a provider-console change:

```bash
aps service add sms-main --force --type uma --uma-adapter twilio.sms ...   # same id as before
aps serve --addr 127.0.0.1:8080                                            # restart; routes are unchanged
aps service routes sms-main                                                # /services/sms-main/webhook
```

What to configure, per adapter:

| Adapter | At the provider (unchanged) | In the service (new) |
| --- | --- | --- |
| `twilio.sms`, `twilio.whatsapp` | Webhook URL, e.g. `https://hooks.example.com/services/sms-main/webhook`; status callbacks may point at the same URL | `--webhook-url` equal to that URL, character for character |
| `meta.whatsapp` | Callback URL `https://hooks.example.com/services/wa-main/webhook` and the verify token | `WHATSAPP_VERIFY_TOKEN` and `WHATSAPP_APP_SECRET` bindings; Meta's `GET` verification and signed `POST`s both arrive at the one URL |
| `relay.messages` | The gateway posts to `https://hooks.example.com/services/relay-main/webhook` with its existing auth headers; it serves a callback for replies | `--option callback_url`, its host in `uma.relay.callback_hosts`, `RELAY_CALLBACK_TOKEN` |
| `http.mail` | The relay posts to `https://hooks.example.com/services/mail-main/webhook` with its existing auth headers | `--option recipients`; nothing for replies: there are none |

How the request is verified:

- **uma checks the signature, once.** aps hands the request to the uma engine
  as it arrived (raw body, headers, query) and runs no signature check of its
  own for a uma service; native services keep theirs. A bad or missing
  signature never reaches routing or the action: Twilio answers `403`, WhatsApp
  Cloud `401`.
- **Twilio signs the public URL, not the host aps saw.** The check uses
  `--webhook-url` plus the query the request arrived with, so a reverse proxy,
  a TLS terminator or a tunnel that rewrites `Host`, `X-Forwarded-Host` or
  `X-Forwarded-Proto` changes nothing. The route does not consult those
  headers; a `--webhook-url` that differs from the URL configured at Twilio
  makes every request `403`.
- **WhatsApp Cloud signs the raw body.** Do not put anything in front of aps
  that re-encodes the body (JSON re-serialisers, charset converters).
- **Bodies over 1 MiB are refused with `413`** before verification.
- **WhatsApp Cloud verification works at last.** The native route accepted
  only `POST`, so Meta's `GET` handshake never reached it through `aps serve`;
  a uma service answers it (`hub.challenge` echoed for the right
  `WHATSAPP_VERIFY_TOKEN`, `403` otherwise). Other methods are refused by the
  receiver.
- **`aps serve --auth-token` applies here as to every route.** A provider
  cannot send a bearer token, so a server started with `--auth-token` answers
  `401` to provider webhooks, native or uma; put authentication for operator
  routes in front of aps instead.

Sender allowlists (`--allowed-number` and the others), routing, reply policy
and conversation history behave as for any message service: they run on the
normalized message after uma accepted the event. A refused sender is answered
`200` (uma already recorded the event for the provider) and the action never
runs; the refusal is in the server log. On Twilio WhatsApp the allowlist keeps
the `whatsapp:` prefix, as it does natively (`--allowed-number whatsapp:+15551230001`).

`aps serve` starts a service's uma engine on its first webhook, so a service
added while the server runs is served without a restart, and rebuilds it when
the service's options, env bindings or profile change. A restart or rebuild
drops uma's in-memory state: replies not yet sent are lost, and the provider's
own retries are not recognised as duplicates. If the engine cannot start (a
binding that resolves to nothing, say) the route answers `503`, which providers
retry; the reason is in the server log, never in the response.

What changes against the aps-native providers, and what to do about it:

- **`--webhook-url` is mandatory for Twilio and must carry no query or
  fragment.** uma verifies `X-Twilio-Signature` over exactly this URL, where
  the aps-native route rebuilds it from forwarded headers. Set the same base
  URL in the Twilio console. `service add` refuses a service without it.
- **Replies are asynchronous Messages API calls, not inline TwiML.** uma
  answers Twilio's webhook at once with an empty TwiML response and sends the
  action's reply afterwards, so the action no longer has to finish inside
  Twilio's webhook timeout. The REST credential (`TWILIO_ACCOUNT_SID` plus
  `TWILIO_AUTH_TOKEN`) and a `--from` number are required, and Twilio posts
  delivery status callbacks to the same `--webhook-url`. A reply is accepted
  when queued; a later provider failure is not reported back to the action.
- **WhatsApp Cloud needs the app secret.** The aps-native route accepts
  unsigned Cloud webhooks when none is set; under uma
  `WHATSAPP_APP_SECRET` is required.
- **MMS media lands in the data directory.** An inbound MMS reaches the
  action as `attachments` with `file://` URLs under
  `<aps data dir>/messenger/uma/<service-id>/`. Files are written owner-only
  and nothing deletes them yet; clear old ones yourself.
- **Flags the bridge ignores warn, not fail.** `--template-name`,
  `--language-code`, `--template-required`, `--verify-token(-env)`,
  `--signing-secret-env`, `--auth-scheme` (except on `relay.messages` and
  `http.mail`) and the other flags listed in
  [Flags that do nothing](uma-migration.md#flags-that-do-nothing-on-a-uma-service)
  are accepted and have no effect: replies are text only, templates are never
  sent, and secrets come from `--env NAME=secret:NAME` bindings alone.
  `service add` prints one `warning:` line per such flag on stderr, saves the
  service and exits `0`; `--format json`, `--format yaml` and `--quiet` silence it.
- **Not carried over:** JSON-bodied Twilio relays have no uma equivalent here.
  `--allowed-number` and the route table keep working: they are aps's, applied
  to the normalized message. Generic relays and the email relay:
  [below](#generic-relays-and-the-email-relay).
- **Sessions and history:** ids keep the aps shape (`whatsapp:` prefixes on
  Twilio WhatsApp). Conversation history is aps's own, in the same store as
  native services: actions get `prior_turns` from it and `aps service
  conversation` reads it. It survives a restart; uma's own in-memory state
  does not. History is keyed by the service id, so a native service you
  convert to uma keeps its history only if you add the uma service under the
  same id with `--force`. A WhatsApp Cloud reply that quotes a message is its
  own session, as before. An event the provider redelivers after a restart,
  once answered, is not run or answered again. A reply uma accepted counts as
  sent in history even if the provider later refuses it. See
  [conversation history](../dev/messenger-architecture.md#conversation-history).

`aps service show` and `aps service routes` report a uma service as `ready`
at `/services/<service-id>/webhook`, with the provider webhook received by the
uma engine. `aps service test --probe` does not apply: it has no synthetic
payload for a uma service and says so. Check the route with a real signed
event, or Meta's `GET` verification with `curl`.

#### Slack workspace chat (`slack.chat`)

`slack.chat` hosts one Slack app install on the Events API.

```bash
aps service add team-chat-uma \
  --type uma \
  --uma-adapter slack.chat \
  --profile assistant \
  --option team_id=T0123ABCD \
  --bot-user-id U0BOT0001 \
  --require-bot-mention \
  --allowed-channel C01ABC2DEF \
  --default-action triage \
  --reply text \
  --env SLACK_BOT_TOKEN=secret:SLACK_BOT_TOKEN \
  --env SLACK_SIGNING_SECRET=secret:SLACK_SIGNING_SECRET
```

- **Request URL.** Set the app's Events API request URL to
  `https://<host>/services/<service-id>/webhook`. Subscribe the bot to
  `message.channels`, `message.groups`, `message.im`, `message.mpim` and
  `app_mention`, with the matching `*:history` scopes; `chat:write` sends the
  reply.
- **Verification.** uma verifies `X-Slack-Signature` (v0 HMAC-SHA256 of the
  version, `X-Slack-Request-Timestamp` and the raw body) with
  `SLACK_SIGNING_SECRET`, in constant time, before it reads anything else. A
  missing, wrong or stale signature (more than five minutes from now, either
  way) answers `401` and never reaches routing, the action or the URL
  verification: an unsigned `url_verification` gets no challenge back. A
  signed one is answered with the challenge as plain text.
- **Workspace and bot user.** `--option team_id` and `--bot-user-id` are
  required (`T...` and `U...` IDs; `auth.test` shows both). Events of another
  workspace are acknowledged and dropped. `--option app_id` (`A...`)
  optionally restricts events to one app.
- **Mentions.** `--require-bot-mention` reports a channel message only when it
  mentions the bot; direct messages always pass. A message and the
  `app_mention` Slack sends for it are one event. A leading `<@bot>` is
  stripped from the text the action sees. The bot's own messages are never
  reported. A message of another bot follows the
  [agent message policy](../dev/configuration.md#agent-messages): by default it
  runs only when it mentions the bot.
- **Replies** are `chat.postMessage` calls, sent asynchronously, in the
  thread of the message they answer: a top-level message starts a thread, a
  thread reply stays in its thread. Text only. A reply's attachments are
  not sent; a reply with no text is an error.
- **Files.** A message that has files and no text reaches the action with one
  attachment per file (type, MIME type, size; no URL, uma does not fetch
  them). The files of a message that also has text are not reported.
- **Not hosted.** Socket Mode (`--receive` must be `webhook`), modals,
  interactions, slash commands, edits, deletions and reactions. Slack still
  gets its `200` for an interaction or slash command, uma records it, and no
  action runs.
- **Flags that do nothing:** `--signing-secret-env` (bind
  `SLACK_SIGNING_SECRET`), `--from`, `--webhook-url`. uma drops a redelivered
  event by its event id; there is no retention to set. `--allowed-channel` and
  `--allowed-number` (a Slack user ID) apply to the normalized message as on
  any service.

##### Migrating from an earlier configuration

Run `aps migrate services`, then set what it reports. `aps migrate services
--dry-run` previews it.

#### Generic relays and the email relay

`relay.messages` takes a `--provider generic` SMS or WhatsApp relay;
`http.mail` takes the email relay. Both authenticate the relay with the generic
webhook auth flags you already use (`--auth-scheme`, `--auth-token-env`,
`--signature-secret-env`, `--option timestamp_header` and the rest of
[Generic Webhook Auth](#generic-webhook-auth)): uma checks them with aps's
header names and signed layout, so the sender keeps working. Differences:

- **The secret comes from a binding.** Natively `--auth-token-env NAME` reads
  the process variable `NAME`; under uma add `--env NAME=secret:NAME` too.
  `service add` refuses the service without it, and without any auth: uma has
  no unauthenticated mode.
- **Two uma defaults need your consent.** aps's own layout leaves the timestamp
  and replay id headers outside the signature; set
  `--option auth_allow_unsigned=true` to accept that as aps did, or
  `--option auth_payload={timestamp}.{body}` once the sender signs them. A secret
  under 16 bytes needs `--option auth_min_secret_bytes=N`; without it the route
  answers `503` and the server log says why.
- **Relay replies go to a callback.** Set `--option callback_url` to the
  endpoint your gateway serves and bind `RELAY_CALLBACK_TOKEN` (sent as
  `Authorization: Bearer`, or in `--option callback_header`). The URL's host must
  be listed in the global configuration, which lists none by default:

  ```yaml
  # ~/.config/aps/config.yaml
  uma:
    relay:
      callback_hosts: [gateway.example.com]
  ```

  Each reply is one `POST` with an `Idempotency-Key`; redirects are not
  followed, and a reply whose answer was lost is not sent again.
- **The email relay is receive only.** No reply rides the webhook answer and
  none is sent: an action's reply is refused, logged, and shown as
  `reply_disabled` in `aps service status`. `service add` warns unless
  `--reply none`. Keep an email service that relies on the reply native.
- **JSON only.** Form bodies are refused; mail may also be posted as
  `message/rfc822` with `--option formats=json,rfc822`. Attachment bytes the
  relay embeds are written under `<aps data dir>/messenger/uma/<service-id>/`;
  attachment and media URLs are passed through, never fetched.

Step-by-step moves: [Generic relay](uma-migration.md#generic-relay-relaymessages)
and [Email relay](uma-migration.md#email-relay-httpmail). Design:
[uma-relay-mail-design.md](../dev/uma-relay-mail-design.md).

#### Microsoft Teams (`microsoft.teams`)

One service is one single-tenant bot registration in one Microsoft Entra
tenant. A bot registered as multi-tenant has no `microsoft.teams` equivalent.

```bash
aps service add teams-uma \
  --type uma \
  --uma-adapter microsoft.teams \
  --profile assistant \
  --default-action handle-teams \
  --reply text \
  --option tenant_id=f8cdef31-a31e-4b4a-93e4-5f571e91255a \
  --option service_url=https://smba.trafficmanager.net/teams/ \
  --env TEAMS_APP_ID=secret:TEAMS_APP_ID \
  --env TEAMS_APP_PASSWORD=secret:TEAMS_APP_PASSWORD
```

- **Messaging endpoint.** Register `POST /services/<service-id>/webhook` as the
  Azure Bot's messaging endpoint.
- **Inbound authentication** is the Bot Framework token in the `Authorization`
  header, checked by uma before anything runs: signature against the Bot
  Framework's published keys, issuer, audience (`TEAMS_APP_ID`), expiry, the
  `serviceurl` claim against the activity, and the key's endorsement for
  Teams. A request that fails any of them is refused with `401` (`403` for the
  endorsement) and reaches no action. There is no secret to set for it, and
  `aps service test --probe` cannot impersonate Microsoft.
- **`tenant_id`** is the tenant ID of the bot's registration (a GUID). Activities
  that name another tenant are acknowledged and dropped. Multi-tenant
  registrations are not supported.
- **`service_url`** is the Bot Connector URL Teams puts on the bot's activities
  (`serviceUrl`). It is where replies and the connector token go, and nowhere
  else. It must be `https` without credentials, query or fragment. The public
  cloud's is the one above; GCC and the other clouds have their own.
- **Credentials.** `TEAMS_APP_ID` plus either the client secret
  (`TEAMS_APP_PASSWORD`) or a certificate: `TEAMS_APP_CERTIFICATE` (the PEM
  certificate registered for the app) with `TEAMS_APP_PRIVATE_KEY` (its PEM RSA
  key, PKCS#1 or PKCS#8). A certificate signs a client assertion (`PS256`) for
  the token request. Not both forms. Bindings resolve on every token request,
  so a rotated secret is used at the next refresh, with no restart.
- **Messages.** The conversation is the aps channel (`channel.id`), a personal
  chat is a direct channel, the team of a channel message is `workspace_id`,
  the bot's `@mention` markup is removed from the text, and a reply to a message
  is its thread. Sender ids are Teams account ids (`29:...`), so
  `--allowed-number` and `--allowed-channel` filter on `29:...` and conversation
  ids. A reply goes to the conversation the message came from, as a reply to it.
- **Messages of other bots** follow the
  [agent message policy](../dev/configuration.md#agent-messages): by default
  they run only when they mention the bot.
- **Not carried.** Attachments are described, not fetched: an attachment-only
  message has empty text and no attachment URL. Only text replies are sent.
  Edits, deletions, reactions and card actions are recorded by uma but start no
  action.
- **Ignored options.** `app_id`, `app_id_env` and `teams_token_url` have no
  effect: bind `TEAMS_APP_ID`, and the token is requested from the tenant's
  Entra endpoint (`service add` warns).

##### Migrating from an earlier configuration

Run `aps migrate services`, then set what it reports. `aps migrate services
--dry-run` previews it.

### Email

```bash
aps service add mail-inbox \
  --type message \
  --adapter email \
  --profile assistant \
  --allowed-sender alice@example.com \
  --allowed-sender '*@partner.org' \
  --default-action handle-email \
  --reply text \
  --auth-scheme bearer \
  --auth-token-env MAIL_BRIDGE_TOKEN
```

An email bridge POSTs `{"from","to","subject","body"}` JSON to the service
URL. `--allowed-sender` accepts exact addresses or `*@domain` globs,
case-insensitive; with none set any sender routes (validation warns). The
bridge authenticates with the generic webhook auth flags (`--auth-scheme`
plus `--auth-token-env` or `--signature-secret-env`); without them the config
is valid but validation warns that the route is open. To read a mailbox
instead of being posted to, see [Mail through uma](uma-mail.md). Details:
[Email](../MESSENGERS_OVERVIEW.md#email) and
[Generic webhook auth](../MESSENGERS_OVERVIEW.md#generic-webhook-auth). To host
it in uma instead, receive only:
[Email relay](uma-migration.md#email-relay-httpmail).

### Ticket Alias Contrast

```bash
aps service add jira-intake \
  --type jira \
  --profile triage \
  --site https://example.atlassian.net \
  --project OPS \
  --default-action triage \
  --reply comment
```

This persists `type: ticket`, `adapter: jira`. It is not a chat message
service and is not mounted at `/services/<id>/webhook`; `aps serve` mounts it
at `/services/jira-intake/ticket/jira` instead. Setup, auth, payloads, and the
[Ticket services](tickets.md).

## Routing Many Organizations On One Number

One service has one `--default-action`. To dispatch by sender instead, give the
service a route table and (optionally) a contacts snapshot:

```bash
aps service add support-line \
  --type whatsapp \
  --profile triage \
  --provider twilio \
  --from whatsapp:+15550100002 \
  --route-table routes/support-line.yaml \
  --contacts contacts/support-line.yaml \
  --env TWILIO_ACCOUNT_SID=secret:twilio_sid \
  --env TWILIO_AUTH_TOKEN=secret:twilio_token
```

Routes match the normalized sender (Twilio `whatsapp:+1555...` and WhatsApp
Cloud `1555...` compare equal), a contact's `org:`, or a `contact:` id, first
match wins in file order, and the last route must be `match: unknown` so
unknown senders always land somewhere (typically triage). Schema and rules:
[Message routing](../dev/message-routing.md).

## Generic Webhook Auth

Providers with a native signature (Twilio, WhatsApp Cloud)
are validated by their provider hook. For everything
else -- the email bridge, an SMS/WhatsApp `--provider generic` relay, or any
provider you want to wrap behind your own HMAC -- set the generic scheme on
`service add`:

| Flag | Option written | Meaning |
| --- | --- | --- |
| `--auth-scheme` | `auth_scheme` | `bearer`, `token`, `hmac-sha256`, `ed25519`, or `slack-signing-secret` |
| `--auth-token-env` | `auth_token_env` | env var holding the bearer/token secret (`Authorization: Bearer ...` or `X-APS-Token`) |
| `--signature-secret-env` | `signature_secret_env` | env var holding the HMAC secret (`X-APS-Signature: sha256=<hex>`) or Ed25519 public key |
| `--option KEY=VALUE` | any | escape hatch for options without a flag, e.g. `timestamp_header`, `require_replay_check=true`, `auth_header`; repeatable; a named flag wins over `--option` on the same key |

Secrets never go on the command line: the flags name environment variables
(on a `uma` service, env bindings).
The literal `auth_token` / `signature_secret` options remain yaml-only, and a
`uma` service never reads them.
`--signing-secret-env` is different: it feeds the WhatsApp
provider-native signature check, not generic auth.

`aps service show <id>` prints the effective result under `auth:` (scheme,
header, env names, timestamp/replay headers) or `auth: none`.

## Testing

Use:

```bash
aps service show support-bot
aps service routes support-bot
aps service status support-bot --base-url https://hooks.example.com
aps service test support-bot
aps serve --addr 127.0.0.1:8080
curl -X POST http://127.0.0.1:8080/services/support-bot/webhook \
  -H 'content-type: application/json' \
  -d '{
    "message": {
      "message_id": 1,
      "from": {"id": 456},
      "chat": {"id": -1001234567890},
      "text": "hello"
    }
  }'
```

For legacy messenger devices, use:

```bash
aps adapter messenger test my-telegram --profile my-agent --channel "-1001234567890"
```

That command exercises the adapter-device mapping pipeline; it does not prove
that `aps serve` is reachable from Telegram, Slack, SMS, or WhatsApp.

## Conversation History

> Availability: unreleased. Requires a build newer than aps/v0.6.0-alpha.0.

Concepts and how-to: [Conversations](conversations.md).

Every routed inbound message and every delivered reply is recorded as a turn,
keyed by the conversation identity (service, platform, channel, sender, and
platform thread). The routed action receives the newest turns of the same
session as `prior_turns` on stdin (default 20; set per service with
`--history-turns N`), plus a `conversation` object with the identity keys.

Inspect what a profile has seen:

```bash
aps service conversation list --service support-bot
aps service conversation show <conversation-id>
aps service conversation show <conversation-id> --limit 5 --format json
```

## Legacy Adapter Devices

Use adapter devices only when you need an external subprocess or existing
device link management:

```bash
aps adapter messenger create my-telegram --type messenger --strategy subprocess
aps adapter messenger link add my-telegram \
  --profile my-agent \
  --mapping "-1001234567890=my-agent=handle-telegram" \
  --default-action "my-agent=default-handler"
aps adapter messenger start my-telegram
aps adapter messenger logs my-telegram -f
```

## Troubleshooting

| Problem | Check |
| --- | --- |
| Service route missing | `aps service routes <service-id>` and `aps serve` |
| Alias resolved unexpectedly | `aps service add <id> --type <alias> --profile <profile> --dry-run` |
| `service config is invalid` on add | Nothing was saved; fix each `config_issue:` line and re-run |
| `already exists` on add | Re-run with `--force` to overwrite the stored service deliberately |
| Message not routed | Confirm `--default-action`, `--route-table`, or legacy channel mapping matches the incoming channel/sender |
| Route table rejected | `aps service show <id>` prints `routing_error:`; every table must end with `match: unknown` |
| Platform cannot reach APS | Check tunnel, DNS, auth token, and `aps serve --addr` binding |
| SMS provider posts forms | Add a relay that converts form fields to JSON before POSTing to APS |

## Security

- Use `aps serve --auth-token` for exposed routes.
- Keep tokens in secret-backed environment variables.
- Treat incoming message text, metadata, and attachments as untrusted input.
- Avoid logging sensitive message content.
- Grant platform apps the minimum permissions needed.
