# Configuration

APS follows the [XDG Base Directory Specification](https://specifications.freedesktop.org/basedir-spec/basedir-spec-latest.html) for all file locations.

## Directory Layout

| Purpose | Priority chain |
|---------|---------------|
| **Data** (profiles, adapters) | `$APS_DATA_PATH` → `$XDG_DATA_HOME/aps` → `~/.local/share/aps` |
| **Config** (settings) | `$XDG_CONFIG_HOME/aps` → `~/.config/aps` |
| **State** (runtime state) | `$XDG_STATE_HOME/aps` → `~/.local/state/aps` |
| **Cache** | `$XDG_CACHE_HOME/aps` → `~/.cache/aps` |

Set `$APS_DATA_PATH` to override all data storage to a custom path (useful for multi-profile setups or portable installs).

## Profile Storage

Profiles are stored under the data directory:

```
~/.local/share/aps/profiles/{profile-id}/
├── profile.yaml       # config, email, squad memberships, scope
├── secrets.env        # secret key-value pairs (mode 0600)
├── notes.md           # profile notes
├── gitconfig          # git configuration (if git enabled)
└── actions/           # profile actions
```

### profile.yaml Fields

```yaml
id: noor
display_name: Noor
email: noor@example.com          # used by adapters, bundles
persona: {}
capabilities: []
preferences:
  shell: /bin/zsh
git:
  enabled: true
isolation:
  level: process
```

A profile can also carry a `messaging` block; see [Agent messages](#agent-messages).

The `email` field is used by:
- Script adapter exec (`APS_EMAIL_FROM` env var)
- Bundle template variable (`${PROFILE_EMAIL}`)
- Set via `aps profile create --email <addr>`

## Global Config File

`~/.config/aps/config.yaml`:

```yaml
prefix: APS                        # environment variable prefix
isolation:
  default_level: process           # process | platform | container
  fallback_enabled: true           # saved; not applied by aps run
capability_sources:
  - /path/to/additional/capabilities
```

**Fields:**

<!-- [[[cog
import subprocess
cog.out(subprocess.check_output(
    ["go", "run", "./internal/tools/configmd", "config-fields"],
    text=True))
]]] -->
| Field | Default | Description |
|-------|---------|-------------|
| `prefix` | `APS` | Prefix for environment variables injected into sessions |
| `isolation.default_level` | `process` | Stored only; no run path reads it. A profile without a level runs at `process` |
| `isolation.fallback_enabled` | `true` | Stored only; no run path reads it, and there is no fallback to a lower level |
| `capability_sources` | `[]` | Additional directories to search for capability definitions |
| `uma.relay.callback_hosts` | `[]` | Hosts (`host` or `host:port`, as in the URL) a `relay.messages` service's `callback_url` may name; empty allows none |
| `uma.relay.allow_http` | `false` | Allow `http` callback URLs for `relay.messages`; local development only, the callback credential travels in clear text |
| `messaging.agent_messages.mode` | `mention` | Which chat messages sent by other agents (bot accounts) an agent runs: `mention` (only those that mention it), `none`, `all` or `topics` (those that mention it or match a topic). A profile's own `messaging.agent_messages` wins; see [Agent messages](#agent-messages) |
| `messaging.agent_messages.topics.hashtags` | `[]` | `topics` mode: hashtags (`deploys` or `#deploys`, case-insensitive) that let an agent message run |
| `messaging.agent_messages.topics.channels` | `[]` | `topics` mode: channels, by id or name, whose agent messages run |
| `messaging.agent_messages.topics.threads` | `[]` | `topics` mode: thread ids whose agent messages run |
| `messaging.agent_messages.topics.senders` | `[]` | `topics` mode: senders, by platform user id or agent name, whose messages run |
<!-- [[[end]]] -->

## Agent messages

A chat message whose sender is another agent, a bot account as the platform
marks it, is run only when it mentions this agent. A profile or the aps
configuration can change that:

```yaml
messaging:
  agent_messages:
    mode: mention   # default; or none | all | topics
    topics:         # used by mode: topics
      hashtags: [deploys, incidents]
      channels: [C0123, incidents]
      threads: [1700000000.000100]
      senders: [U456, agent-b]
```

The block sits in a profile's `profile.yaml` and in `config.yaml`. The profile's
value wins over the configuration's, and the configuration's over the built-in
default (`mention`). The mode is taken from the first of them that sets one;
topics listed in the profile replace the configuration's topics.

| Mode | An agent message runs |
|------|-----------------------|
| `mention` | Only if it mentions this agent: the platform's mention of the bot user, or `@<name>` in the text, `name` being the profile id or its display name (case-insensitive, whole word) |
| `none` | Never |
| `all` | Always |
| `topics` | If it mentions this agent, or matches a listed topic |

Topics: a hashtag is a whole `#tag` in the text (`#deploys` is not
`#deploys2`), case-insensitive; a channel is an id or name; a thread is an id;
a sender is a platform user id or an agent name. Channel, thread and sender
are matched against what aps carries in the normalized message, which for
several providers is the id alone.

Rules that hold in every mode:

- Messages from people are not affected; the service's allowlists still apply
  to them and to agent messages alike.
- The agent's own messages are never run.
- Commands and button presses from an agent follow the same policy. A command
  has no platform mention, so in `mention` mode it needs `@<name>` in its text.
  Of the providers that run interactions, Discord and Telegram report no
  sender kind for them (a bot cannot press a Discord button; a Telegram
  command from a bot is not told from one from a person), so there they run
  as a person's would.
- Chat providers only (Slack, Discord, Telegram, Teams). Mail is not affected.
- A refused agent message is logged at debug level with the service id and the
  mode, never the text.
- An unknown `mode`, an unknown key or a malformed `topics` block keeps the
  service from starting, with an error naming the key
  (`messaging.agent_messages.topics.hashtags: must be a list of strings`). It
  is never read as the default.

How each provider says a sender is an agent: Slack, a `bot_id` or the
`bot_message` subtype; Discord, a bot, system or webhook author; Telegram,
`is_bot`; Teams, a `28:` account id or the role `bot`. A provider can limit
which messages reach aps at all: Discord reports a server message only when it
mentions the bot.

## Migration from Legacy Paths

If you previously used APS before XDG support (profiles stored in `~/.agents/profiles/`), run:

```bash
aps migrate
```

This moves profiles from `~/.agents/profiles/` to `~/.local/share/aps/profiles/` (or your configured data path). The migration:

- Copies each profile directory
- Preserves all files including secrets
- Skips if source and destination are the same path
- Does not delete the original (remove manually after verifying)

Config migration (adding `isolation` block to existing config) runs automatically on startup.

## Adapter Path Sanitization

When exporting adapters or profiles, absolute paths containing the home directory are automatically replaced with `~` placeholders for portability:

```yaml
# On export
ssh_key_path: ~/.ssh/id_rsa

# On import — expanded back to absolute path
ssh_key_path: /Users/alice/.ssh/id_rsa
```

This applies to SSH key paths and DID identity key paths.

## Key Files

| File | Purpose |
|------|---------|
| `internal/core/paths.go` | `DataDir()`, `ConfigDir()`, `StateDir()`, `CacheDir()` |
| `internal/core/config.go` | `LoadConfig()`, `SaveConfig()`, `MigrateConfig()` |
| `internal/core/profile.go` | `MigrateProfilesFromLegacy()` |
| `internal/core/profile_export.go` | `SanitizePathsForExport()`, `RestorePathsFromImport()` |
