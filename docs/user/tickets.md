# Ticket Services

Ticket services receive work-item events (Jira, Linear, GitLab) and
route them to a profile action. They are the inbox-shaped sibling of
[message services](messengers.md): same `aps service` grammar, different
payload shape and route. Email is not a ticket adapter: a mailbox is hosted
by a message service, see [Mail through uma](uma-mail.md).

## Route

Every ticket service is mounted by `aps serve` (and `aps service start`) at:

```text
POST /services/<service-id>/ticket/<adapter>
```

`aps service status <id>` and `aps service routes <id>` print the same path.

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/servicemd", "ticket-adapters"],
    text=True))
]]] -->
| Adapter alias | Canonical service | Inbound payload | Maturity |
| --- | --- | --- | --- |
| `github` | `type: ticket`, `adapter: github` | route mounted; payloads rejected until a normalizer lands | component |
| `gitlab` | `type: ticket`, `adapter: gitlab` | GitLab issue/MR/note webhook JSON | ready |
| `jira` | `type: ticket`, `adapter: jira` | Jira issue/comment webhook JSON | ready |
| `linear` | `type: ticket`, `adapter: linear` | Linear issue/comment webhook JSON | ready |
<!-- [[[end]]] -->

There is no service-less catch-all: a POST to a ticket route whose service
does not exist is `404`, a service of another type is `400`, and an adapter
that does not match the persisted service is `400`. A service of the retired
`email` adapter answers `410`; `aps migrate services` moves it to `http.mail`.

## Create A Ticket Service

```bash
aps profile create inbox

aps service add support-inbox \
  --type jira \
  --profile inbox \
  --default-action triage \
  --reply status

aps service show support-inbox
aps service routes support-inbox
aps service status support-inbox --base-url https://hooks.example.com
aps service test support-inbox
```

`--type jira` resolves to `type: ticket`, `adapter: jira`. The persisted
record lives at the path `aps service add` prints; edit it to set options
that have no flag yet.

### Lock The Route Down

Ticket routes reuse the generic service auth every message service has.
Set one of these options on the service record:

```yaml
options:
  default_action: triage
  # bearer token (Authorization: Bearer <token>); auth_scheme defaults to bearer
  auth_token_env: SUPPORT_INBOX_TOKEN
  # or: HMAC-SHA256 of the raw body in X-APS-Signature (sha256=<hex>)
  # signature_secret_env: SUPPORT_INBOX_SECRET
  # optional replay/timestamp hardening
  # require_timestamp: "true"      # X-APS-Timestamp, 5m tolerance
  # require_replay_check: "true"   # X-APS-Delivery-ID, rejected when seen
  # who may open tickets (exact addresses, IDs, handles, or globs)
  allowed_senders: "*@corp.example, vip@example.com"
```

| Check | Option(s) | Failure |
| --- | --- | --- |
| Request auth | `auth_token` / `auth_token_env` (bearer or `auth_scheme: token` + `auth_header`), `signature_secret` / `signature_secret_env` (HMAC-SHA256), `require_timestamp`, `require_replay_check` | `401` |
| Sender allowlist | `allowed_senders` (CSV; `*`/`?` globs; matched against author email, ID, handle) | `403` |
| Dispatch target | `default_action` or a `routing:` table | `422` when neither claims the ticket |

`aps service test` warns when neither request auth nor `allowed_senders` is
set.

## Payloads

Post the provider's own webhook body: Jira, Linear and GitLab issue, merge
request and comment events. The normalizer maps each onto one ticket
(`id`, `kind`, `channel_id`, `thread_id`, `title`, `body`, `author`, `labels`,
`created_at`), keeping the original document in `metadata.raw`.

## What The Action Receives

The routed action reads one JSON document on stdin: the normalized ticket
fields at the top level plus `service_id` and `route_key`
(`<channel_id>#<thread_id>`). Its stdout is the reply body.

```json
{
  "id": "SUP-1",
  "adapter": "jira",
  "kind": "issue",
  "channel_id": "SUP",
  "thread_id": "SUP-1",
  "title": "Cannot log in",
  "body": "Password reset link never arrives.",
  "author": {"id": "a1", "name": "Alice", "email": "alice@example.com"},
  "service_id": "support-inbox",
  "route_key": "SUP#SUP-1",
  "metadata": {"raw": {"...": "..."}}
}
```

The webhook response is status metadata plus the action output:

```json
{"status": "success", "body": "<action stdout>", "ticket_id": "SUP-1", "thread_id": "SUP-1", "target": "jira_comment", "timestamp": "..."}
```

`status` is `failed` when the action exited non-zero; the HTTP status stays
`200` because the ticket was received and dispatched. `500` means the action
could not be started (unknown profile/action, executor error).

## Route By Sender

One service has one `--default-action`. To dispatch by author instead, give
the service a route table (and optionally a contacts snapshot), exactly as
for message services; the author's email address is the sender key:

```bash
aps service add support-inbox \
  --type jira \
  --profile inbox \
  --route-table routes/support-inbox.yaml \
  --contacts contacts/support-inbox.yaml
```

```yaml
# routes/support-inbox.yaml
routes:
  - match: "*@vip.example"
    profile: concierge
    action: escalate
  - match: org:acme
    action: acme-triage
  - match: unknown
    action: triage
```

The decision is stamped on the ticket as `metadata.routing`. Schema and rules:
[Message routing](../dev/message-routing.md).

## Testing

```bash
aps service test support-inbox                 # validate config, print route
aps service status support-inbox               # last inbound/outbound event
```

Inbound and outbound events (status, sender, ticket ID) are recorded on the
service record; `aps service status` shows the latest of each.
