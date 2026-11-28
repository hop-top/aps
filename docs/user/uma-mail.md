# Mail Through uma

> Availability: unreleased. Requires a build newer than aps/v0.6.0-alpha.0.

`--type uma` hosts a mailbox in an in-process uma engine. Four adapters
cover the ways mail reaches a profile action, and all four are run by
`aps serve`. None has a webhook, except `google.mail` and `microsoft.mail`
with push turned on.

| `--uma-adapter` | Mail comes from | Replies go out through |
| --- | --- | --- |
| `imap.mail` | An IMAP mailbox (IDLE, or polling on a server without it) | SMTP submission of the same account |
| `smtp.mail` | An SMTP listener `aps serve` opens (an MX, or a local MTA handing mail over) | An SMTP relay you name |
| `google.mail` | A Gmail mailbox, by `users.history` polling, and Pub/Sub push when set | `users.messages.send` |
| `microsoft.mail` | A Microsoft 365 or Outlook.com mailbox, by a Graph delta query, and change notifications when set | `createReply`, then `send` |

For mail posted to aps by a relay you run, use `http.mail` (receive only):
[Email relay](uma-migration.md#email-relay-httpmail).

Profiles, actions, routing (`--default-action`, `--route-table`), reply policy
(`--reply`) and the sender allowlist (`--allowed-sender`) work as for any
message service. A service with no allowed sender accepts mail from anyone
and validation warns: set `--allowed-sender`.

## How the receiver runs

`aps serve` starts one receiver per mail service when it starts and stops it
on shutdown, next to the services it serves. No other command starts one:
`aps service start` says the service receives under `aps serve` and prints no
webhook URL. The service's webhook route (`/services/<id>/webhook`) answers
`404` to every request, except for a `google.mail` or `microsoft.mail` service
with push turned on (see [Push](#push)).

The receive mode is `mailbox` (`imap.mail`, `google.mail`, `microsoft.mail`)
or `listener` (`smtp.mail`). It is the default, and the only one: leave
`--option receive` unset, or set it to the mode; `webhook` is a validation
error.

A receiver that fails to start or stops is logged and started again after 1s,
2s, 4s and so on up to 60s; the other services are not affected. A log line
names the service, the failure class and uma's safe reason, never a credential,
an address or a message. The receiver reads its service when `aps serve`
starts; a changed service takes effect at the next start.

The engine's state is in memory. A mailbox receiver reads the last hour of the
mailbox again at every start. A message that was already answered is not run
again: the reply is in the service's conversation history, under an id the
provider assigned (the IMAP mailbox position, the Gmail or Graph message id).
A message whose action sent no reply runs again.

## imap.mail

```bash
aps service add support-mail \
  --type uma --uma-adapter imap.mail --profile my-agent \
  --option address=support@example.com \
  --option imap_host=imap.example.com \
  --option smtp_host=smtp.example.com \
  --allowed-sender '*@partner.org' \
  --default-action handle-mail --reply text \
  --env IMAP_USERNAME=support@example.com \
  --env IMAP_PASSWORD=secret:IMAP_PASSWORD
```

| Option | Required | Meaning |
| --- | --- | --- |
| `address` | yes | The mailbox address; replies are sent from it |
| `imap_host` | yes | The IMAP server |
| `imap_security` | no | `tls` (default, implicit TLS, port 993), `starttls` (143) or `plain` |
| `imap_port` | no | Overrides the mode's port |
| `smtp_host` | yes | The SMTP submission server replies go through |
| `smtp_security` | no | `tls` (465), `starttls` (default, 587) or `plain` |
| `smtp_port` | no | Overrides the mode's port |
| `mailbox` | no | The mailbox read; `INBOX` by default |
| `oauth_provider` | with OAuth2 | `google` or `microsoft`: whose token endpoint the refresh token goes to |
| `tenant_id` | with OAuth2 at Microsoft | Tenant ID or domain, or `common`, `organizations`, `consumers` |

`plain` reaches only a loopback address (a local mail store or bridge), and
the adapter refuses it for any other host. Certificates are always verified
against the system roots. The mailbox is read without changing a flag and
without expunging; `\Seen` is never set.

The first start delivers the messages that arrived in the last hour. Replies
are not copied to a Sent mailbox; a server that files submitted mail itself
does so as it always does.

## smtp.mail

```bash
aps service add mx \
  --type uma --uma-adapter smtp.mail --profile my-agent \
  --option listen=127.0.0.1:2525 \
  --option recipients=support@example.com,help@example.com \
  --option address=support@example.com \
  --option relay_host=smtp.example.com \
  --allowed-sender '*@partner.org' \
  --default-action handle-mail --reply text \
  --env SMTP_USERNAME=support@example.com \
  --env SMTP_PASSWORD=secret:SMTP_RELAY_PASSWORD
```

| Option | Required | Meaning |
| --- | --- | --- |
| `listen` | yes | `host:port` the listener binds, and nothing else |
| `insecure_remote` | no | `true` allows a `listen` host that is not loopback |
| `recipients` | yes | Addresses the listener accepts mail for, comma separated. Mail to any other address is refused at RCPT with `550 5.1.1` |
| `address` | yes | The address replies are sent from |
| `hostname` | no | The name the listener greets with; the domain of `address` by default |
| `relay_host`, `relay_security`, `relay_port` | host required | The relay replies are submitted to; `starttls` on 587 by default, as `smtp_*` above |
| `oauth_provider`, `tenant_id` | with OAuth2 | As for `imap.mail` |

The listener takes plain SMTP: no STARTTLS and no AUTH. For that reason it
binds only the address `listen` names, and refuses a `listen` that is not
loopback (`127.0.0.0/8`, `::1`, `localhost`) unless `insecure_remote=true` is
set too. With it, `service add` and `aps serve` warn, loudly, that anyone who
can reach the address can submit mail. An empty host (`:25`) and `0.0.0.0` are
not loopback. Put an MTA in front for the internet: it terminates TLS, applies
its own policy and hands mail to this listener on loopback. A recipient is
matched with its domain case-insensitive and its local part exactly.

Each accepted message carries the evidence uma gathers (SPF, DKIM, DMARC) as
`sender_assurance` in the message metadata; it grades the sender and never
proves it. The listener answers `250` only after the message is accepted for
the action, and a refusal it can retry (a restart in flight) is a `451`, so
the sending MTA keeps the mail. Port 25 and its privileges are yours to
arrange.

## google.mail

```bash
aps service add gmail-support \
  --type uma --uma-adapter google.mail --profile my-agent \
  --option address=support@example.com \
  --allowed-sender '*@partner.org' \
  --default-action handle-mail --reply text \
  --env GOOGLE_CLIENT_ID=secret:GOOGLE_CLIENT_ID \
  --env GOOGLE_CLIENT_SECRET=secret:GOOGLE_CLIENT_SECRET \
  --env GOOGLE_REFRESH_TOKEN=secret:GOOGLE_REFRESH_TOKEN
```

`address` is optional: without it the mailbox is the refresh token's user
(`me`). The token needs the scopes `gmail.readonly` and `gmail.send` (or
`gmail.modify`, which covers both). Obtaining a refresh token is Google's
OAuth 2.0 flow; aps only exchanges it, at `oauth2.googleapis.com`.

The receiver reads `users.history` from the stored history id every five
minutes (see `poll_interval_ms`); a first start synchronizes the inbox
messages of the last hour. Without push, a message can wait up to the poll
interval. Replies are sent into the Gmail thread of the message they answer.

## microsoft.mail

```bash
aps service add outlook-support \
  --type uma --uma-adapter microsoft.mail --profile my-agent \
  --option tenant_id=contoso.example.com \
  --allowed-sender '*@partner.org' \
  --default-action handle-mail --reply text \
  --env MICROSOFT_CLIENT_ID=secret:MICROSOFT_CLIENT_ID \
  --env MICROSOFT_CLIENT_SECRET=secret:MICROSOFT_CLIENT_SECRET \
  --env MICROSOFT_REFRESH_TOKEN=secret:MICROSOFT_REFRESH_TOKEN
```

| Option | Required | Meaning |
| --- | --- | --- |
| `tenant_id` | yes | Tenant ID or domain, or `common`, `organizations`, `consumers`; names the token endpoint |
| `mailbox` | no | User ID or user principal name; the signed-in user (`/me`) by default |

The token needs the delegated or application permissions `Mail.ReadWrite` and
`Mail.Send`. Obtaining a refresh token is the Microsoft identity platform's
flow; aps exchanges it at `login.microsoftonline.com`, for the tenant named.
Only the global cloud is hosted.

The receiver resumes a delta query on the inbox every five minutes (see
`poll_interval_ms`), and a first start reads the messages of the last hour.
Without change notifications, a message can wait up to the poll interval. A
reply is created as a reply to the received message, updated and sent.

## Poll interval and push

Both mailbox adapters poll, and push is opt-in next to the polling, which
stays on as the safety net for notifications the provider drops.

`poll_interval_ms` (`google.mail`, `microsoft.mail`) is the wait between two
reads of the mailbox, in milliseconds, from `30000` (30 seconds) to `3600000`
(one hour); unset is five minutes. The adapter spreads each wait by 10% so
mailboxes do not poll in phase. A value outside the bounds, or one that is not
a whole number, is refused by `service add` and at start.

### Push

With push on, `aps serve` still runs the receiver, and the service's webhook
route (`POST /services/<id>/webhook`) is mounted for the provider. With push
off the route answers `404` as before. The route is served by the receiver's
own engine, so a notification wakes that receiver; until the receiver runs,
the route answers `503` and the provider retries. Push settings are read when
`aps serve` starts, like the rest of the service.

The adapter, not aps, authenticates every push before it reads anything. aps
adds no check of its own in front of it.

`google.mail`: Pub/Sub push. The receiver keeps a `users.watch` on the inbox
for the topic and renews it; Gmail notifies the topic, and a push subscription
on it posts to the service's webhook URL with authentication enabled.

| Option | Required with `topic` | Meaning |
| --- | --- | --- |
| `topic` | | The Pub/Sub topic, `projects/<project>/topics/<topic>`; setting it turns push on |
| `push_audience` | yes | The audience the subscription's OIDC token carries; the webhook URL, unless the subscription says otherwise |
| `push_service_account` | yes | The email of the service account the subscription authenticates as |

A push is accepted only with a bearer token signed by a current Google key,
issued by Google, for `push_audience`, naming `push_service_account` with a
verified email, and unexpired. A missing token is answered `401`, a rejected
one `403`, and neither reaches Gmail. A valid push reads one history page and
runs the mail it finds, and wakes the receiver. Grant the Pub/Sub service
account `gmail-api-push@system.gserviceaccount.com` publish rights on the
topic.

`microsoft.mail`: Graph change notifications. The receiver keeps a
subscription on the inbox for `notification_url` and renews it.

| Option or binding | Required | Meaning |
| --- | --- | --- |
| `notification_url` | | The public `https` URL of the service webhook, `<public base>/services/<id>/webhook`; setting it turns push on. A URL with another path gets a warning: the notifications arrive only if a proxy maps it to the route |
| `MICROSOFT_NOTIFICATION_SECRET` | with `notification_url` | A secret of at least 16 bytes; the subscription's `clientState` is derived from it (HMAC), and the secret never reaches Graph |

The webhook answers Graph's `validationToken` handshake, and accepts a
notification only when its `clientState` matches, compared in constant time;
a request with none that does is answered `403`. A notified message is read
from the mailbox by its id and runs the action. Lifecycle notifications
(reauthorization, subscription removal, missed) wake the receiver.

## Credentials

A binding is `--env NAME=secret:NAME`, resolved against the profile secret
store and then the environment on every use; a literal value also works.
Which bindings a service needs depends on the kind of credential.

| Adapter | Password | Client certificate | OAuth2 refresh token |
| --- | --- | --- | --- |
| `imap.mail` (IMAP and submission, one credential) | `IMAP_USERNAME`, `IMAP_PASSWORD` | `IMAP_CLIENT_CERT`, `IMAP_CLIENT_KEY` (PEM) | `IMAP_USERNAME`, `IMAP_OAUTH_CLIENT_ID`, `IMAP_OAUTH_REFRESH_TOKEN`; `IMAP_OAUTH_CLIENT_SECRET` |
| `smtp.mail` (the relay) | `SMTP_USERNAME`, `SMTP_PASSWORD` | `SMTP_CLIENT_CERT`, `SMTP_CLIENT_KEY` (PEM) | `SMTP_USERNAME`, `SMTP_OAUTH_CLIENT_ID`, `SMTP_OAUTH_REFRESH_TOKEN`; `SMTP_OAUTH_CLIENT_SECRET` |
| `google.mail` | | | `GOOGLE_CLIENT_ID`, `GOOGLE_REFRESH_TOKEN`; `GOOGLE_CLIENT_SECRET` |
| `microsoft.mail` | | | `MICROSOFT_CLIENT_ID`, `MICROSOFT_REFRESH_TOKEN`; `MICROSOFT_CLIENT_SECRET`; with push, `MICROSOFT_NOTIFICATION_SECRET` |

A service binds one kind completely; `service add` names a binding that is
missing, and refuses two kinds at once. A client certificate authenticates
with SASL EXTERNAL over TLS. `smtp.mail` needs a credential for the relay
only; the listener takes none.

OAuth2: the client secret is optional for a public client. The access token
is requested from the refresh token, kept in memory, and renewed a minute
before it expires and after a rejection. The token endpoint belongs to the
provider (`google`, or `microsoft` with the tenant), never to an option or a
binding, so a service cannot send its credentials elsewhere. A refresh token
the provider rotates is written back to the secret a `secret:NAME` binding
names; for any other binding the rotated token lives in memory until the
restart, and aps logs that. A refused refresh (`invalid_grant`) names the
binding to replace. IMAP retrieval and SMTP submission of one account share
one refresh.

## What an action gets

| Field | Value |
| --- | --- |
| `platform` | `email` |
| `sender.id` | The `From` address, domain lowercased, local part as sent |
| `channel.id` | The mailbox address (`imap.mail`, `google.mail`, `microsoft.mail`; `me` when no address or mailbox is set), or the recipient the message was addressed to (`smtp.mail`) |
| `text` | The text body, or the text of an HTML body |
| `thread.id` | The root of the conversation: the first `References` entry, else `In-Reply-To`, else the message's own `Message-ID` |
| `id` | Stable provider id (`imap:<mailbox>:<uidvalidity>:<uid>`, `gmail:<id>`, `graph:<id>`); for `smtp.mail`, uma's. Never the `Message-ID`, which the sender chooses |
| metadata `subject`, `message_id`, `in_reply_to`, `references` | From the headers |
| metadata `sender_assurance` | SPF, DKIM and DMARC grade, `smtp.mail` |
| attachments | Bytes staged by uma become `file://` attachments of the action; the rest are described only |

A reply answers the sender, in the thread, with the subject `Re: ...`,
`In-Reply-To` the message and `References` the chain. Replies are plain text.
Mail marked automated (an `Auto-Submitted` value other than `no`, or a null
reverse path) is not run: answering an auto-responder starts a loop.
`imap.mail` and `smtp.mail` see the header; Gmail and Graph do not surface it
to aps, so on those two the allowed senders are the guard.

Not carried: attachments are not sent in replies; edits, deletions and flag
changes are recorded by uma and start no action; mailbox state (read, archive,
labels) is not changed by aps.

## Move an email ticket service

The aps-native email ticket service (`type: ticket`, `adapter: email`) is
gone: the ticket adapters are Jira, Linear, GitLab and GitHub. Its migration
rewrites the service to `type: message`, `adapter: uma`,
`uma_adapter: http.mail`:

| Carried | As |
| --- | --- |
| `default_action`, or the route table | Unchanged |
| `allowed_senders` | Unchanged |
| Request authentication (`auth_scheme`, `auth_token_env`, `signature_secret_env`, `auth_header`, `timestamp_header`, `require_timestamp`, `timestamp_tolerance`, `replay_id_header`, `require_replay_check`) | Unchanged. A variable named by `*_env` becomes the binding `secret:NAME`, which reads the same variable |
| A literal `auth_token` or `signature_secret` | Moved into the binding its `*_env` option names, else `MAIL_WEBHOOK_TOKEN` or `MAIL_WEBHOOK_SECRET`; the literal option is dropped |
| `reply` | `none`: `http.mail` receives only |

What the old configuration cannot supply is reported by name, and is yours to
set: `recipients` (the addresses `http.mail` accepts mail for), and, when the
old service had no request authentication, `auth_scheme` with
`auth_token_env` or `signature_secret_env` (`http.mail` has no
unauthenticated mode). A timestamp or replay header the signature does not
cover needs `auth_allow_unsigned=true` or an `auth_payload` that signs it.

Two things change for whatever posts to the service:

- The request body is `http.mail`'s format, not the flat JSON of the ticket
  service (`from`, `to`, `subject`, `body`, `message_id`, ...). See
  [Email relay](uma-migration.md#email-relay-httpmail) for the body.
- A reply is not returned in the HTTP response. `http.mail` receives only: the
  action runs, and its reply is not sent anywhere. To answer the sender, read
  the mailbox with one of the adapters above instead.

The route changes with the type: `POST /services/<id>/webhook`, not
`/services/<id>/ticket/email`.

## Names

Options: `address`, `imap_host`, `imap_port`, `imap_security`, `smtp_host`,
`smtp_port`, `smtp_security`, `mailbox`, `oauth_provider`, `tenant_id`,
`listen`, `insecure_remote`, `hostname`, `relay_host`, `relay_port`,
`relay_security` (with `recipients`, as `http.mail` has it), `poll_interval_ms`,
`topic`, `push_audience`, `push_service_account`, `notification_url`.

Bindings: `IMAP_USERNAME`, `IMAP_PASSWORD`, `IMAP_CLIENT_CERT`,
`IMAP_CLIENT_KEY`, `IMAP_OAUTH_CLIENT_ID`, `IMAP_OAUTH_CLIENT_SECRET`,
`IMAP_OAUTH_REFRESH_TOKEN`, `SMTP_USERNAME`, `SMTP_PASSWORD`,
`SMTP_CLIENT_CERT`, `SMTP_CLIENT_KEY`, `SMTP_OAUTH_CLIENT_ID`,
`SMTP_OAUTH_CLIENT_SECRET`, `SMTP_OAUTH_REFRESH_TOKEN`, `GOOGLE_CLIENT_ID`,
`GOOGLE_CLIENT_SECRET`, `GOOGLE_REFRESH_TOKEN`, `MICROSOFT_CLIENT_ID`,
`MICROSOFT_CLIENT_SECRET`, `MICROSOFT_REFRESH_TOKEN`,
`MICROSOFT_NOTIFICATION_SECRET`; and, only in a migrated
service, `MAIL_WEBHOOK_TOKEN`, `MAIL_WEBHOOK_SECRET`.
