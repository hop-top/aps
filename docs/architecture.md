# Architecture — aps

Last updated: 2026-09-03
Author: $USER

## Purpose

`hop.top/aps` is the Agent Profile System — a local-first
identity, capability, and credential envelope that lets
commands run "as" a profile. Each profile binds: an identity
(email, persona, capabilities), a workspace scope, an
isolation level, and a set of adapters that integrate with
external systems (email, messengers, mobile devices, A2A
peers).

## Context

aps is the identity substrate for the hop-top ecosystem. When
hop, tlc, rux, or any other tool needs to know "who is acting
and with what privileges", they consult aps. Profiles are
local YAML files; the system is designed to work offline and
without a central server.

Cross-references:

- [kit](https://github.com/hop-top/kit) — CLI substrate; bus, charm v2, lipgloss
- [cxr](https://github.com/hop-top/cxr) — execution framework (subprocess / script / builtin handler routing)
- [upgrade](https://github.com/hop-top/upgrade) — version checks
- [wsm](https://github.com/hop-top/wsm/blob/main/docs/architecture.md) — workspace state; aps profiles link to workspaces by name
- tlc — task ledger; assignee resolution uses aps profile ID
- [a2aproject/a2a-go](https://github.com/a2aproject/a2a-go) — Agent-to-Agent protocol (external)

## Containers

| Container | Path | Role |
|---|---|---|
| `aps` CLI | `cmd/aps/` | Cobra-based CLI |
| `aps serve` HTTP API | `internal/server/` | Optional REST server for profiles, sessions, A2A tasks |
| Adapters | `<data-dir>/adapters/` + `<data-dir>/profiles/<id>/adapters/` | Per-profile or global adapter binaries |
| Profile registry | `<data-dir>/profiles/<id>/profile.yaml` | YAML files; one per profile |
| Session registry | `<data-dir>/sessions/registry.json` | Active session tracking |
| Conversation store | `<data-dir>/messages/conversations.db` | SQLite; message-service turns (created lazily) |

`<data-dir>` resolves via `internal/core/paths.go`
(`core.GetDataDir()`): `$APS_DATA_PATH` > `$XDG_DATA_HOME/aps` >
`~/.local/share/aps`. Linux-style on every platform (deliberate — see
the justification comment in `paths.go`). Legacy `~/.agents/profiles/`
data is migrated by `MigrateProfilesFromLegacy`.

## Components

### Profile management (`internal/core/profile.go`, 687L)

YAML profile load / save. Enforces the `WorkspaceLink`,
`Persona`, `Capabilities`, and `Scope` isolation contracts.
Profile data is per-machine (`<data-dir>/profiles/<id>/`).

### Adapter system (`internal/core/adapter/`)

Multi-strategy dispatch. An adapter has a `strategy`
(`subprocess` / `script` / `builtin`) and a `type`:

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/adaptermd", "kinds-inline"],
    text=True))
]]] -->
(actuator / desktop / messenger / mobile / protocol / scheduler / sense)
<!-- [[[end]]] -->

Adapters are auto-discovered from `<data-dir>/adapters/` and
per-profile dirs. Each declares itself via `manifest.yaml`.

The messenger adapter (`messenger_adapter.go`) ships with a
migration path from legacy messenger configs. Mobile pairing
(`mobile/`) uses a token + QR-code flow with optional
approval, persisted to a per-profile device registry.

### Workspace association (`profile.go:117-121`)

`WorkspaceLink {name, scope, ScopeRules}` ties a profile to a
workspace. The link is lightweight — aps does not enforce
workspace existence; it only stores the reference. wsm owns
workspace state.

### Session engine (`internal/core/session/`)

Sessions move through `active → terminated`. The registry at
`<data-dir>/sessions/registry.json` tracks `{session_id:
{profile_id, status, ...}}`. Loose JSON parsing tolerates
corruption — deletes still work even if the file is partially
broken.

### Adapter exec (`internal/cli/adapter/exec.go` + `internal/core/adapter/script_exec.go`)

`aps adapter exec <name> <action>` is the primary integration
point. Scripts receive a curated environment:

- `APS_EMAIL_FROM` resolved from `profile.email` (or `--from` override)
- `APS_EMAIL_ACCOUNT`
- `EMAIL_<INPUT>*` for each `--input k=v`

Default email backend is `himalaya`; scripts handle IMAP / SMTP details.

Stateless: each call runs the backend and returns its output — no
inbox, no turn store, nothing to query afterwards. Tracked
conversations go through message services (next section).

### Message services + conversation store (`internal/adapters/messenger/`)

The stateful pipeline. `aps service add --type
telegram|slack|sms|whatsapp|teams` (Discord: `--type uma --uma-adapter discord.chat`; email: `--type message
--adapter email`) persists a service route; `aps serve` mounts it via
`adapter.go`. Per inbound event:

- `POST /services/{service}/webhook` → `handler.go` loads the service
  and picks the provider normalizer (`normalizer.go`)
- `NormalizedMessage.ConversationState()` (`internal/core/messenger/types.go`)
  derives `ConversationID` (service + platform [+ workspace] + channel
  [+ sender for DM / phone]) and `SessionID` (conversation [+ platform
  thread])
- `router.go` resolves `default_action` or the sender route table
  (`internal/core/msgroute/`), then runs the profile action through
  `ExecuteRun` (`internal/core/protocol/core.go`)
- action stdin carries `conversation` + `prior_turns` of the same
  session (default 20; `--history-turns N`)
- inbound turn recorded when routed; outbound turn only after a
  delivered reply

Store (`internal/core/messenger/history.go` + `history_sqlite.go`): SQLite at
`<data-dir>/messages/conversations.db`, table `message_turns`, opened
lazily on the first recorded turn — never by route registration or
read-only commands. Newest 500 turns per conversation; older pruned on
append. Store errors are logged and never block routing, execution, or
delivery. Query: `aps service conversation list|show`
(`internal/cli/service/conversation.go`). Full spec:
[message-conversation-policy.md](dev/message-conversation-policy.md);
flow diagrams: [messenger-architecture.md](dev/messenger-architecture.md).

### Event bus (`internal/events/events.go` + `internal/cli/bus.go`)

Topics:

- `aps.profile.created`, `.updated`, `.deleted`
- `aps.adapter.linked`, `.unlinked`

Wired through kit/bus → dpkms cross-process hub via env vars
(`APS_BUS_ADDR`, `APS_BUS_TOKEN`). If the token is missing,
bus is disabled with a stderr warning; adapter commands still
work (fire-and-forget).

### Isolation layer (`internal/core/isolation/`)

Three level settings, one implemented:

- `process` (default) — environment injection only; child process as the
  invoking user, no sandbox. Implemented in `internal/core/execution.go`.
- `platform` — sandbox-user adapters (macOS, Linux) exist in this package.
  Not wired into the CLI: `RunCommand` / `RunAction` return
  `platform isolation not yet implemented`.
- `container` — Docker adapter exists in this package. Not wired into the
  CLI: same `not yet implemented` error.

Nothing outside tests imports this package. The `strict` / `fallback`
profile fields, `isolation.default_level`, `isolation.fallback_enabled`, and
the fallback resolver in `manager.go` are not consulted on the run path. The
protocol adapter (`internal/core/protocol`, used by `aps serve` and the
messenger and ticket routers) applies the same check as `RunAction`: it
refuses `platform` and `container` profiles before starting anything. tmux capture for session logs.

### Capability system (`internal/core/capability/`)

Capability discovery + enforcement. Capabilities are typed
strings declared on profile (`capabilities: []`). Adapters
gate actions on required capabilities.

### Org hierarchy (`internal/core/org/` + `internal/cli/org/`)

Optional reporting hierarchy across profiles. `Profile.ReportsTo`
names the supervisor (agent or `type: human` profile); the core
package is a pure, I/O-free graph over loaded profiles (`Build`,
`Chain`, `DirectReports`, `TransitiveReports`, `Roots`, `Validate`)
— visited-set guarded, typed `CycleError`, deterministic (sorted by
id). `org.Channels` derives each node's reachable channels
(`a2a`/`acp`/`email`/`webhooks`) purely from profile config.

CLI: `aps org check` (graph findings incl. unloadable files;
non-zero exit gates CI), `aps org show <id>` (chain + reports +
`--depth` + channels column), `aps org snapshot`
(`--all`/`--root`/`--squad`; `--snapshot-format
json|yaml|tree|mermaid`; `--output` atomic file write).
`--reports-to`/`--type` on `profile create`/`edit` are write-strict
(existence / self-ref / cycle checks); reads stay tolerant so `org
check` can surface bad on-disk data. `reports_to` changes reuse the
`aps.profile.updated` event with `fields: ["reports_to"]`. See
[ADR 0002](adr/0002-reporting-hierarchy.md).

### Bundle resolution (`internal/core/bundle/`)

Capability + action discovery; binary execution logging.

### Collaboration (`internal/core/collaboration/`)

Multi-agent workspace primitives: conflict resolution, task
dispatch, shared context. Powers `aps workspace` subcommand.

### Multi-device (`internal/core/multidevice/`)

Offline queue, sync manager, presence tracking. Foundation
for mobile + desktop device pairing.

## Public surfaces

### CLI

```
aps profile [new\|show\|list\|delete\|update]
aps run <profile> -- <cmd>
aps env <profile>
aps adapter exec <name> <action> [--profile <id>] [--input k=v] [--from email]
aps adapter [create\|start\|stop\|link\|unlink\|list\|status\|logs]
aps service [add\|list\|show\|status\|start\|stop\|test\|routes\|conversation]
aps session [list\|inspect\|logs\|terminate\|delete]
aps action [list\|show\|run]
aps workspace [use\|list\|show\|join\|members\|agents\|send\|tasks\|task\|ctx\|conflicts\|resolve\|policy]
aps a2a [show-card\|fetch-card\|send-task\|get-task\|list-tasks\|subscribe-task\|cancel-task\|server]
aps acp [server\|toggle]
aps capability [list\|show\|install]
aps org [check\|show\|snapshot]
aps bundle [list\|show]
aps serve --addr <host:port>
```

### Profile schema

YAML at `<data-dir>/profiles/<id>/profile.yaml`:

```yaml
id: noor
display_name: "Noor"
email: "jad+noor@ideacrafters.com"
type: agent            # agent (default) | human; write-strict, read-tolerant
reports_to: jad        # optional supervisor profile id; validated on write
persona: { tone, style, risk }
capabilities: [...]
accounts: { service: { username } }
preferences: { language, timezone, shell }
workspace: { name, scope, scope_rules }
isolation: { level, strict, fallback }
a2a: { protocol_binding, listen_addr, public_endpoint }
acp: { enabled, transport, listen_addr, port }
mobile: { enabled, port, max_devices, allowed_capabilities }
identity: { did, ... }
squads: [...]
scope: { file_patterns, operations, tools, secrets, networks }
```

File permissions enforced at `0600` (per `SECURITY.md`).

### Adapter manifest

`<adapter-dir>/manifest.yaml`:

```yaml
name: email
type: messenger
strategy: subprocess
backend: himalaya
config:
  actions:
    - name: send
      script: ./scripts/send.sh
    - name: read
      script: ./scripts/read.sh
    - name: list
      script: ./scripts/list.sh
```

### Adapter exec convention

```bash
aps adapter exec email send --profile noor \
  --input to=user@example.com \
  --input subject="Hello"
```

Env passed to script: `APS_EMAIL_FROM`, `EMAIL_TO`,
`EMAIL_SUBJECT`, ... (each `--input k=v` becomes `EMAIL_K=v`).

### REST API (`aps serve`)

| Endpoint | Method | Purpose |
|---|---|---|
| `/profiles` | GET | List |
| `/profiles/{name}` | GET | Detail |
| `/sessions` | GET | List active sessions |
| `/sessions/{id}` | GET | Session detail |
| `/profiles/{p}/actions/{a}` | POST | Run action |
| `/services/{service}/webhook` | POST | Message-service ingress; provider webhook → normalize → route → record |
| `/workspaces` | GET | Workspace list |
| `/workspaces/{ws}/ctx/{key}` | PUT | Context update |
| `/a2a/tasks` | POST | Submit A2A task |
| `/a2a/tasks/{id}` | GET | Task status |

Auth: `Authorization: Bearer <token>` if `--auth-token` set.

## Integrations

| Integration | Where | Notes |
|---|---|---|
| `hop.top/kit` | `go.mod` | Bus (kafka-like), charm v2, event publishing |
| `hop.top/cxr` | `internal/core/adapter/manager.go` | Execution routing (subprocess / script / builtin) |
| `hop.top/upgrade` | `go.mod` | Version checker; release.md integration |
| `a2aproject/a2a-go` v0.3.4 | `go.mod` | Agent-to-agent protocol (HTTP + JSON) |
| Workspace | profile YAML `workspace` field | Decoupled — no direct wsm import |
| tlc | implicit | Profile shows caps / workspace / identity; no tlc dep |
| ctxt | per-profile `scope` field | Manages file patterns, tools, secrets, networks |
| Bus (dpkms hub) | kit/bus + env-based auth | Optional; missing token = disabled |

## Build / test / release

### Makefile

| Target | Runs |
|---|---|
| `make all` | build + test + lint |
| `make build` | `go build -ldflags "-X .../version.Version=..."` |
| `make test` | test-go + test-workflows |
| `make test-go` | `go test -v ./...` |
| `make test-unit` | `tests/unit/...` |
| `make test-e2e` | `tests/e2e/...` |
| `make test-stories` | `bash scripts/test-stories.sh` (doc-driven tests) |
| `make test-workflows` | `act push` (run GHA locally) |
| `make lint` | golangci-lint |
| `make lint-docs` | `bash scripts/check-links.sh` |
| `make release` | goreleaser |

### CI (`.github/workflows/`)

`build.yml` (govulncheck + Go 1.27), `ci.yml` (multi-OS test matrix), `coverage.yml` (codecov), `lint.yml` (golangci-lint), `platform-adapter-tests.yml`, `release.yml` (goreleaser on `v*` tags), `security.yml` (gosec weekly), `docker-user-journey.yml` (E2E in Docker).

### Code stats

450 Go files; ~91.5K LOC including tests.

## Architecture decisions

Embedded specs (`internal/core/assets/docs/`):

- [SPEC.md](../internal/core/assets/docs/SPEC.md) — goals, non-goals, library choices (cobra, charm, yaml, dotenv)
- [PROFILES.md](../internal/core/assets/docs/PROFILES.md) — profile creation, YAML schema, capabilities, accounts
- [CLI.md](../internal/core/assets/docs/CLI.md) — full command reference
- [SECURITY.md](../internal/core/assets/docs/SECURITY.md) — secrets management (`0600`), file permissions, best practices
- [ISOLATION.md](../internal/core/assets/docs/ISOLATION.md) — isolation level status
- [SESSIONS.md](../internal/core/assets/docs/SESSIONS.md) — session lifecycle, tmux log capture
- [WEBHOOKS.md](../internal/core/assets/docs/WEBHOOKS.md) — event-driven action dispatch

A2A protocol ADRs at `docs/specs/005-a2a-protocol/adrs/` (9
ADRs on serialisation, transport, ordering, compression).

Plans at `docs/plans/`: integration gaps (agntcy), kit
adoption, CloudEvents bus design, server docs matrix.

## Evolution

### Recent significant changes

- Bus env-based auth (`a63aeea`) — replaces hardcoded dev token
- Connect to dpkms cross-process bus hub (`a05284a`)
- Profile lifecycle events from CLI commands (`1738225`)
- Bus-backed event types and publisher (`a445ad6`)
- Contact adapter + cardamum backend + CLI (`48de285`)
- Email adapter scaffold + exec command (`6fd1125`, `a7d954b`)
- Adopted hop.top/kit + full v2 charm migration (`64ebca0`)
- Lipgloss tables, huh prompts, error consistency (`91f3e88`)
- Go 1.26.1 + CI fixes (`b522729`)
- Adopted hop.top/cxr (`3b83ed1`)
- Integrated hop.top/upgrade (`f2f3e20`)

### Trend

Bus + adapter exec hardening; email / contact adapters; kit /
cxr adoption complete.

## Open questions

1. **Adapter discovery order.** Two scan paths (`~/.agents/adapters/` + per-profile). Tie-break rule when same name registered in both?
2. **Bus fallback.** Missing `APS_BUS_TOKEN` disables bus silently. Should it be louder, or optional-by-design?
3. **Session registry corruption.** Loose JSON parsing tolerates damage. Periodic compaction strategy?
4. **Workspace coupling.** Lightweight (name + scope only). Should aps verify workspace existence at link-time, or stay decoupled?
5. **Mobile device pairing.** QR / token → optional approval → registry. Revocation flow per-device or bulk?
6. **kit / cxr boundary.** cxr handles handler routing (subprocess / script / builtin); kit provides bus + charm v2. No shared executor protocol — is this intentional?
7. **`aps adapter exec` env safety.** `buildScriptEnv()` merges OS environ + profile + inputs. No special isolation for env (process-scoped only). Adequate for secrets in env vars?
