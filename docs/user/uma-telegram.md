# Host a Telegram Bot Through uma

> Availability: unreleased. Requires a build newer than aps/v0.6.0-alpha.0.

`--type uma --uma-adapter telegram.messages` hosts a Telegram bot in an
in-process uma engine. The aps-native `--type telegram` provider stays the
default and keeps working. This page configures the uma-hosted service and
lists what differs from the native one.

## Configure

```bash
aps service add telegram-support \
  --type uma --uma-adapter telegram.messages --profile my-agent \
  --option bot_username=my_support_bot \
  --allowed-chat "-1001234567890" \
  --default-action handle-telegram --reply text \
  --env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN \
  --env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:TELEGRAM_WEBHOOK_SECRET_TOKEN
```

| Setting | Required | Meaning |
| --- | --- | --- |
| `--env TELEGRAM_BOT_TOKEN` | yes | Bot token from BotFather |
| `--env TELEGRAM_WEBHOOK_SECRET_TOKEN` | in webhook mode | Webhook secret token, 16 to 256 characters of `A-Z a-z 0-9 _ -` |
| `--option bot_username` | yes | Bot username without `@`, ending in `bot`; a mention names it |
| `--option bot_id` | no | Bot user ID; read from the token (the number before the colon) when unset |
| `--option mentions_only=true` | no | In a group, supergroup or channel, run the action only for messages that mention the bot, reply to it, or are commands for it. Private chats always run |
| `--allowed-chat` | no | aps chat allowlist, applied to the normalized message |

Set the webhook once at Telegram, with the same secret token, and ask for the
update types uma reads:

```bash
curl -sS "https://api.telegram.org/bot$TOKEN/setWebhook" \
  -d url="https://hooks.example.com/services/telegram-support/webhook" \
  -d secret_token="$TELEGRAM_WEBHOOK_SECRET_TOKEN" \
  -d 'allowed_updates=["message","edited_message","channel_post","edited_channel_post","message_reaction","callback_query"]'
```

The route is `/services/<id>/webhook`, as for the native provider.

## Request authentication

uma checks the `X-Telegram-Bot-Api-Secret-Token` header on every request,
before it reads anything else, in constant time. A request with no header, an
empty one or a wrong one is answered `401` and reaches nothing. Unlike the
native provider, where the secret is optional (a warning), a uma Telegram
webhook service always needs one: `service add` refuses a service without the
binding, and a service whose secret resolves to nothing or is shorter than 16
bytes answers its webhook `503` and logs which binding to fix.

## Receive mode

`--option receive=webhook` is the default and takes updates at the service's
webhook, as above. `--option receive=polling` reads them by long polling
(`getUpdates`) instead; any other value is a validation error naming
`webhook, polling`.

```bash
aps service add telegram-support \
  --type uma --uma-adapter telegram.messages --profile my-agent \
  --option bot_username=my_support_bot --option receive=polling \
  --default-action handle-telegram --reply text \
  --env TELEGRAM_BOT_TOKEN=secret:TELEGRAM_BOT_TOKEN
```

In polling mode:

- No webhook secret binding is needed, and none is read. Do not set a webhook
  for the bot: Telegram refuses `getUpdates` while a webhook is set, and aps
  never sets or deletes one.
- `aps serve` starts the receiver when it starts and stops it on shutdown, in
  the same process that serves the other services. No other command starts
  one; `aps service start` reports that the service receives by polling
  under `aps serve` and prints no webhook URL. A webhook service is unchanged: it starts on its first request.
- The service's webhook route (`/services/<id>/webhook`) answers `404` to every
  request, whatever header it carries; nothing posted there reaches an action.
- Updates run the action and the reply goes out as in webhook mode. The
  engine's state is in memory, so after a restart Telegram redelivers what
  was not yet confirmed; an update already answered is not run again.

A receiver that fails to start or stops is logged and started again after
1s, 2s, 4s and so on up to 60s between attempts; the other services are not
affected. Each log line names the service, the failure class and uma's
safe reason, never the token or a message.

Run one serving process per service in polling mode. Telegram answers a second
`getUpdates` reader of the same bot, or a bot with a webhook set, with a
conflict; the receiver that gets it logs `class=conflict` with that hint and
retries on the backoff above. There is no lock between processes.

The receiver reads its service when `aps serve` starts. A changed service
takes effect at the next start of `aps serve`. A webhook service, by
contrast, is rebuilt on its next request after a change.

## Differences from the native provider

| Behaviour | Native | uma-hosted |
| --- | --- | --- |
| Webhook secret token | Optional; compared when set | Required, at least 16 bytes; checked by uma |
| Text, caption, photo, document, audio, voice, video, sender, chat, forum topic, reply thread, group and channel posts, messages of other bots | Normalized | Same |
| File attachments | `telegram:file:<id>` descriptors, never fetched | Same |
| Sender and chat names | First and last name, username, chat title | The numeric id; uma carries ids only |
| Message id | `telegram:update:<update id>` | `telegram:message:<chat id>:<message id>` |
| Bot command (`/start payload`) | Run, the command text as the message text | Run, the full command text (`/start payload`) as the message text; `telegram_update_kind` is `command`. Commands addressed to another bot (`/start@other_bot`) are not run |
| Button press (`callback_query`) | Run, `callback_data` as text | Run, `callback_data` as the message text; `telegram_update_kind` is `callback_query`. The pressed button's message id is `telegram_message_id`; the callback query id is not available, uma keeps it to itself |
| Reply to a button press | Ordinary message; the press is never answered, so the client shows a progress bar | Ordinary message; uma then answers the callback query, with no text, to clear the progress bar. An action that sends no reply leaves the bar until Telegram clears it |
| Edit of a message already seen | Runs the action again | Not run: a message update |
| Edit of a message never seen | Runs the action | Runs the action |
| Reaction updates | Not handled | Not run |
| Reply | `sendMessage` text, in the chat, topic and as a reply | Same, queued and sent by the engine. The reply to a command or button press goes to the chat, not into a forum topic, and quotes nothing: uma places a reply in a topic only through the message it answers |
| Reply over 4096 characters | Sent; Telegram refuses it | Refused before sending |
| Flood control | None | Waited out and retried by uma |
| Delivery status | `success` once sent | `accepted` once queued; later failures are not reported to the action |

Commands and button presses follow the same service policy as a message from
that chat (`allowed_chats`) and are de-duplicated the same
way, so a redelivery runs the action once. `mentions_only` does not apply to
them: a command for the bot and a press on its own button are always for it.

A service that depends on actions re-running when a message is edited, or on
replies inside forum topics to commands and button presses, should stay on
the native provider.
