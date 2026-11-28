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
| `--env TELEGRAM_WEBHOOK_SECRET_TOKEN` | yes | Webhook secret token, 16 to 256 characters of `A-Z a-z 0-9 _ -` |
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
service always needs one: `service add` refuses a service without the
binding, and a service whose secret resolves to nothing or is shorter than 16
bytes answers its webhook `503` and logs which binding to fix.

## Receive mode

Webhook only, as the native provider. uma can also long-poll `getUpdates`, but
that needs a receiver loop owned by the serving process, and `aps serve`
starts a uma service on its first webhook request. A polling service is not
available.

## Differences from the native provider

| Behaviour | Native | uma-hosted |
| --- | --- | --- |
| Webhook secret token | Optional; compared when set | Required, at least 16 bytes; checked by uma |
| Text, caption, photo, document, audio, voice, video, sender, chat, forum topic, reply thread, group and channel posts, messages of other bots | Normalized | Same |
| File attachments | `telegram:file:<id>` descriptors, never fetched | Same |
| Sender and chat names | First and last name, username, chat title | The numeric id; uma carries ids only |
| Message id | `telegram:update:<update id>` | `telegram:message:<chat id>:<message id>` |
| Bot command (`/start`) | Run as text | Not run: uma reports it as an interaction, which the bridge does not read |
| Button press (`callback_query`) | Run, `callback_data` as text | Not run: an interaction |
| Edit of a message already seen | Runs the action again | Not run: a message update |
| Edit of a message never seen | Runs the action | Runs the action |
| Reaction updates | Not handled | Not run |
| Reply | `sendMessage` text, in the chat, topic and as a reply | Same, queued and sent by the engine |
| Reply over 4096 characters | Sent; Telegram refuses it | Refused before sending |
| Flood control | None | Waited out and retried by uma |
| Delivery status | `success` once sent | `accepted` once queued; later failures are not reported to the action |

A service that depends on commands, button presses or edits should stay on the
native provider.
