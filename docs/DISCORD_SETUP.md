# Discord Message Service Guide

> Availability: unreleased. Requires a build newer than aps/v0.6.0-alpha.0.

`--type uma --uma-adapter discord.chat` hosts a Discord bot application in an
in-process uma engine. This page configures it and lists what it does and does
not do. Discord is hosted by uma only.

Everything runs from `aps serve`. By default the bot reads Discord's Gateway
(messages, slash commands and component presses all arrive there), so the
service needs no public URL. With `receive=interactions` the service's webhook
is the application's Interactions Endpoint URL instead.

## Prerequisites

1. A Discord application with a bot, from the
   [Discord Developer Portal](https://discord.com/developers/applications).
2. The bot token (Bot page), the application ID and, for
   `receive=interactions`, the public key (General Information page).
3. The bot user's ID: with Developer Mode on, right-click the bot in a server's
   member list and copy its ID. It is usually the application ID, but the two
   are separate settings.
4. The bot added to your server (OAuth2 URL generator, scope `bot`, with the
   permissions to view and send messages in the channels it serves).

## Configure

```bash
aps service add discord-support \
  --type uma --uma-adapter discord.chat --profile my-agent \
  --option application_id=1000000000000000001 \
  --option bot_user_id=1100000000000000001 \
  --allowed-guild 1300000000000000003 \
  --allowed-channel 1200000000000000002 \
  --default-action handle-discord --reply text \
  --env DISCORD_BOT_TOKEN=secret:DISCORD_BOT_TOKEN

aps serve
```

| Setting | Required | Meaning |
| --- | --- | --- |
| `--env DISCORD_BOT_TOKEN` | yes | Bot token |
| `--option application_id` | yes | Application ID, a snowflake |
| `--option bot_user_id` | yes | Bot user ID, a snowflake; what the bot wrote is never run, and a mention of it addresses the bot |
| `--env DISCORD_PUBLIC_KEY` | `receive=interactions` only | Application public key, 64 hex characters; uma verifies every request to the endpoint against it |
| `--option receive` | no | `gateway` (default) or `interactions`; one mode per service |
| `--allowed-channel`, `--allowed-guild`, `--allowed-number` | no | aps allowlists on the normalized message; `--allowed-number` takes Discord user IDs |

The bot token never appears in logs or errors.

## Receive modes

### Gateway (default)

`aps serve` starts one receiver per gateway service when it starts and stops
it on shutdown. No other command starts one: `aps service start` reports that
the service receives by gateway under `aps serve`, and prints no webhook URL.

- The receiver identifies at the Gateway with the bot token, heartbeats, and
  resumes a dropped session by itself. Messages, slash commands and component
  presses run the action; edits, deletions and reactions are not run.
- The service's webhook route (`/services/<id>/webhook`) answers `404` to every
  request, whatever it carries; nothing posted there reaches an action.
- A receiver that fails to start or stops is logged and started again after
  1s, 2s, 4s and so on up to 60s between attempts; other services are not
  affected. A log line names the service, the failure class and uma's safe
  reason, never the token or a message. A token Discord refuses, or a token of
  another bot than `application_id` and `bot_user_id` name, keeps failing on
  that backoff until the service is fixed.
- Run one serving process per service. There is no lock between processes, and
  two of them would both run each message.
- The receiver reads its service when `aps serve` starts. A changed service
  takes effect at the next start.
- The bot is limited to mentions (see below), so uma does not ask Discord for
  the privileged message-content intent: the Developer Portal needs no intent
  switched on.

### Interactions endpoint

```bash
aps service add discord-commands \
  --type uma --uma-adapter discord.chat --profile my-agent \
  --option application_id=1000000000000000001 \
  --option bot_user_id=1100000000000000001 \
  --option receive=interactions \
  --default-action handle-discord --reply text \
  --env DISCORD_BOT_TOKEN=secret:DISCORD_BOT_TOKEN \
  --env DISCORD_PUBLIC_KEY=secret:DISCORD_PUBLIC_KEY
```

Set the application's Interactions Endpoint URL to
`https://<host>/services/<service-id>/webhook`. uma checks the
`X-Signature-Ed25519` signature over `X-Signature-Timestamp` and the raw body
on every request, before it reads anything else. A missing, wrong or stale
(more than five minutes) signature is answered `401` and reaches nothing; uma
answers Discord's `PING` itself. This mode carries interactions only: plain
messages never arrive there. A gateway service takes interactions too, as long
as no Interactions Endpoint URL is set at Discord; once one is, Discord sends
commands and presses to it.

## What runs

| Event | The action runs for | Channel and thread |
| --- | --- | --- |
| Message in a server channel | The text, with a leading mention of the bot removed. Only when the message mentions the bot | The channel; a message in a thread is a thread (`topic`) of the channel the thread hangs off |
| Direct message | The text. No mention needed | The direct message channel, type `direct` |
| Reply to a message | The text; the quoted message is the thread (`reply`) unless the message is in a thread | The channel |
| Slash command | `/name arguments`, where a subcommand is part of the name (`/ticket close`) and the arguments are a JSON object of option name to value, or a context menu command's target ID | The channel, and the thread it came from |
| Button or select | The component's custom id; selected values are in the `discord_values` metadata | The channel, and the thread it came from |
| Modal submission, autocomplete | Not run | n/a |
| Message of a bot or webhook | Per the [agent message policy](dev/configuration.md#agent-messages): by default only when it mentions the bot | As for a message |

Metadata keys: `discord_channel_id`, `discord_parent_channel_id` (in a thread),
`discord_guild_id`, `discord_message_id`, `discord_bot_mentioned`; for
interactions `discord_update_kind` (`command` or `component`) and
`discord_command`. The sender is the user ID. A message's guild is the
workspace.

Guild messages that do not mention the bot are not run: Discord withholds
their content from bots without the privileged message-content intent. A
service cannot lift this today.

A message is run once. Discord redelivers events after a reconnect and a
restart empties the engine's memory, so a message already answered is looked up
in the conversation history and not run again.

### Allowlists

`--allowed-channel` matches the channel (for a thread, the channel it hangs
off), `--allowed-guild` the server and `--allowed-number` the sender's user ID.
uma reports no server for an interaction, so a service with `--allowed-guild`
refuses its slash commands and button presses; use `--allowed-channel` or
`--allowed-number` to restrict those. A refused message or interaction is not
run and is not answered.

## Replies

The action's text reply is sent as a message in the channel the message was
written in, quoting it, with every mention suppressed (a reply never pings
anyone). A slash command is answered by editing the "thinking" message Discord
shows once the command is acknowledged; a button or select is answered with a
follow-up message. uma acknowledges every interaction inside Discord's three
seconds and the answer may follow for fifteen minutes.

- Text only, at most 2000 characters; a longer reply is refused before
  sending, never cut. Attachments and embeds are not sent.
- Delivery status is `accepted` once the reply is queued; a later failure is not
  reported to the action.
- uma waits out Discord's rate limits and retries.
- A reply to a message written in a thread is posted in the channel the thread
  hangs off, as a plain message; the answer to a slash command or button
  pressed in a thread lands in that thread.

## Differences to know about

| Behaviour | uma-hosted service |
| --- | --- |
| Names | Sender and channel names are the IDs; uma carries IDs only |
| Attachments | Described (type, size) for a message that has no text; the files are not downloaded and carry no URL |
| Message ID | The message's snowflake; an interaction's is `discord:interaction:<id>` |
| Interaction channel type | `group`: uma reports no server or channel type for an interaction, so a direct message interaction is not marked `direct` |
| `aps service test --probe` | Not supported: a gateway service has no webhook, and requests to the endpoint are signed by Discord |
| Edits, deletions, reactions | Recorded by uma, not run |

## Move a service from the previous provider

Services created with `--type discord` use a provider that is gone. Move each
one:

```bash
aps migrate services
```

The command rewrites each such service into a `discord.chat` service: the bot
token binding stays as it is, the application public key moves to the
`DISCORD_PUBLIC_KEY` binding wherever the service held it, the allowlists,
default action, routing and reply mode carry over, and the receive mode becomes
`gateway` (or `interactions` for a service set to receive interactions). It
removes the options only the old provider read: the public key options and the
generic webhook authentication.

It never invents a value. It reports what the service still needs; set each
with `aps service add <id> --force`, repeating the service's other settings:

| Reported | Set it with |
| --- | --- |
| `application_id` | `--option application_id=<snowflake>` |
| `bot_user_id` | `--option bot_user_id=<snowflake>` |
| `DISCORD_PUBLIC_KEY` | `--env DISCORD_PUBLIC_KEY=secret:DISCORD_PUBLIC_KEY`, for `receive=interactions` only |
| `DISCORD_BOT_TOKEN` | `--env DISCORD_BOT_TOKEN=secret:DISCORD_BOT_TOKEN`, if the service had no token binding |

The service keeps its id, so its route is unchanged.

A relay that POSTs Discord message JSON to `/services/<id>/webhook` is no
longer accepted. The Gateway replaces it: remove the relay or bot process and
let `aps serve` read the Gateway. A service that only ever took signed
interactions keeps its endpoint URL and uses `receive=interactions`.

## Troubleshooting

| Problem | Check |
| --- | --- |
| Nothing runs in a server channel | The message must mention the bot; the bot must be in the server and see the channel |
| `service start` prints no webhook URL | Expected for a gateway service; the receiver runs under `aps serve` |
| Receiver keeps failing | The `uma receiver failed` log line's class and reason; the token, `application_id` and `bot_user_id` must belong to the same bot |
| Interactions Endpoint URL rejected by Discord | `receive=interactions`, `DISCORD_PUBLIC_KEY` bound and the route reachable from Discord |
| Slash commands do nothing on a gateway service | No Interactions Endpoint URL may be set at Discord for the application |
| Commands refused with `--allowed-guild` set | Restrict commands with `--allowed-channel` or `--allowed-number` instead |
| Reply refused | Over 2000 characters, or not text |
| Route missing | `aps service routes discord-support`; for a gateway service there is none by design |

## Security

- Grant the bot the minimum channel permissions.
- Use `aps serve --auth-token` for exposed routes.
- Keep the bot token in a secret-backed binding.
- The endpoint is verified by Discord's signature only; nothing unsigned
  reaches an action.
- Validate all message content in profile actions.
