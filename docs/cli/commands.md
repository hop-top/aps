# Aps CLI command reference

Every aps command, flag, and subcommand, rendered from the live cobra
command tree (`internal/tools/climd`). The reference is split into one
page per top-level command group under [`commands/`](commands/); this
page indexes the groups and holds the root `aps` command. The regions
between the cog markers are generated — do not edit them by hand.
Regenerate with `make docs-gen`; CI's `make docs-check` fails when a
page drifts from the command tree or a group has no page.

For global flags, exit codes, and the `--note|-n` inventory, see
[reference.md](reference.md).

<!-- [[[cog
import os, subprocess
climd = [os.environ["CLIMD_BIN"]] if os.environ.get("CLIMD_BIN") else ["go", "run", "./internal/tools/climd"]
cog.out(subprocess.check_output(climd + ["--index"], text=True))
]]] -->
## Command groups

| Group | Description | Commands |
| --- | --- | --- |
| [`aps a2a`](commands/a2a.md) | Manage A2A (Agent-to-Agent) protocol operations | 13 |
| [`aps acp`](commands/acp.md) | Manage ACP (Agent Client Protocol) server | 3 |
| [`aps action`](commands/action.md) | Manage and execute profile actions | 4 |
| [`aps adapter`](commands/adapter.md) | Manage adapters (messengers, protocols, mobile, desktop) | 37 |
| [`aps alias`](commands/alias.md) | Manage command aliases | 5 |
| [`aps bundle`](commands/bundle.md) | Manage capability bundles | 7 |
| [`aps capability`](commands/capability.md) | Manage capabilities (tools, configs, dotfiles) | 12 |
| [`aps chat`](commands/chat.md) | Chat with a profile-backed assistant | 1 |
| [`aps completion`](commands/completion.md) | Generate completion script | 3 |
| [`aps config`](commands/config.md) | Inspect aps configuration | 3 |
| [`aps contact`](commands/contact.md) | Manage contacts via adapter | 8 |
| [`aps directory`](commands/directory.md) | Manage AGNTCY Directory registration and discovery | 5 |
| [`aps docs`](commands/docs.md) | Generate documentation | 1 |
| [`aps env`](commands/env.md) | Output environment variables for configured capabilities | 1 |
| [`aps identity`](commands/identity.md) | Manage DID-based agent identity | 7 |
| [`aps listen`](commands/listen.md) | Subscribe to bus topics for a profile and print events as JSONL | 1 |
| [`aps migrate`](commands/migrate.md) | Migrate legacy configurations to new formats | 3 |
| [`aps observability`](commands/observability.md) | Manage OpenTelemetry observability | 2 |
| [`aps org`](commands/org.md) | Inspect the reporting hierarchy across profiles | 4 |
| [`aps policy`](commands/policy.md) | Manage workspace access policies | 7 |
| [`aps profile`](commands/profile.md) | Manage agent profiles | 20 |
| [`aps run`](commands/run.md) | Run a command in a profile context | 1 |
| [`aps serve`](commands/serve.md) | Start protocol server | 1 |
| [`aps service`](commands/service.md) | Manage profile-facing services | 11 |
| [`aps session`](commands/session.md) | Manage sessions | 8 |
| [`aps skill`](commands/skill.md) | Manage Agent Skills | 8 |
| [`aps squad`](commands/squad.md) | Manage agent squads (topology, membership, scope) | 13 |
| [`aps status`](commands/status.md) | Show aps configuration and runtime status | 1 |
| [`aps toolspec`](commands/toolspec.md) | Print the aps tool specification (commands, flags, errors, workflows) | 1 |
| [`aps upgrade`](commands/upgrade.md) | Check for and install updates | 2 |
| [`aps version`](commands/version.md) | Print version information | 1 |
| [`aps voice`](commands/voice.md) | Manage voice sessions and the voice backend service | 6 |
| [`aps webhook`](commands/webhook.md) | Manage Webhook server | 3 |
| [`aps workspace`](commands/workspace.md) | Manage multi-agent workspaces | 30 |

## aps

Agent Profile System CLI

### Synopsis

Agent Profile System CLI

Run aps with no arguments to launch the interactive TUI.

Pass a profile ID to start a session for that profile, or pass a profile
ID followed by a command to run that command under the selected profile.

```
aps [flags]
```

### Options

```
      --format string                  Output format (csv, human, json, table, text, yaml) (default "table")
  -h, --help                           help for aps
      --help-all[=true|false]          Show all commands and global flags
      --help-instance[=true|false]     Show only instance commands
      --help-interact[=true|false]     Show only interact commands
      --help-management[=true|false]   Show only management commands
      --help-organize[=true|false]     Show only organize commands
      --help-pipelines[=true|false]    Show only pipelines commands
      --help-security[=true|false]     Show only security commands
      --instance string                backend instance to target (defaults to config)
      --no-color[=true|false]          Disable ANSI color
      --no-hints[=true|false]          Suppress next-step hints after command output
      --no-redact[=true|false]         disable redaction of secrets/PII in logs and output (DEBUG ONLY)
      --offline[=true|false]           Disable network access
  -p, --profile string                 profile id (no default; workspace commands and the policy principal id fall back to $APS_PROFILE)
      --quiet[=true|false]             Suppress non-essential output
  -V, --verbose count                  Increase log verbosity (-V=debug, -VV=trace)
      --workspace string               workspace id (defaults to active workspace)
```

### SEE ALSO

* [aps a2a](commands/a2a.md#aps-a2a)	 - Manage A2A (Agent-to-Agent) protocol operations
* [aps acp](commands/acp.md#aps-acp)	 - Manage ACP (Agent Client Protocol) server
* [aps action](commands/action.md#aps-action)	 - Manage and execute profile actions
* [aps adapter](commands/adapter.md#aps-adapter)	 - Manage adapters (messengers, protocols, mobile, desktop)
* [aps alias](commands/alias.md#aps-alias)	 - Manage command aliases
* [aps bundle](commands/bundle.md#aps-bundle)	 - Manage capability bundles
* [aps capability](commands/capability.md#aps-capability)	 - Manage capabilities (tools, configs, dotfiles)
* [aps chat](commands/chat.md#aps-chat)	 - Chat with a profile-backed assistant
* [aps completion](commands/completion.md#aps-completion)	 - Generate completion script
* [aps config](commands/config.md#aps-config)	 - Inspect aps configuration
* [aps contact](commands/contact.md#aps-contact)	 - Manage contacts via adapter
* [aps directory](commands/directory.md#aps-directory)	 - Manage AGNTCY Directory registration and discovery
* [aps docs](commands/docs.md#aps-docs)	 - Generate documentation
* [aps env](commands/env.md#aps-env)	 - Output environment variables for configured capabilities
* [aps identity](commands/identity.md#aps-identity)	 - Manage DID-based agent identity
* [aps listen](commands/listen.md#aps-listen)	 - Subscribe to bus topics for a profile and print events as JSONL
* [aps migrate](commands/migrate.md#aps-migrate)	 - Migrate legacy configurations to new formats
* [aps observability](commands/observability.md#aps-observability)	 - Manage OpenTelemetry observability
* [aps org](commands/org.md#aps-org)	 - Inspect the reporting hierarchy across profiles
* [aps policy](commands/policy.md#aps-policy)	 - Manage workspace access policies
* [aps profile](commands/profile.md#aps-profile)	 - Manage agent profiles
* [aps run](commands/run.md#aps-run)	 - Run a command in a profile context
* [aps serve](commands/serve.md#aps-serve)	 - Start protocol server
* [aps service](commands/service.md#aps-service)	 - Manage profile-facing services
* [aps session](commands/session.md#aps-session)	 - Manage sessions
* [aps skill](commands/skill.md#aps-skill)	 - Manage Agent Skills
* [aps squad](commands/squad.md#aps-squad)	 - Manage agent squads (topology, membership, scope)
* [aps status](commands/status.md#aps-status)	 - Show aps configuration and runtime status
* [aps toolspec](commands/toolspec.md#aps-toolspec)	 - Print the aps tool specification (commands, flags, errors, workflows)
* [aps upgrade](commands/upgrade.md#aps-upgrade)	 - Check for and install updates
* [aps version](commands/version.md#aps-version)	 - Print version information
* [aps voice](commands/voice.md#aps-voice)	 - Manage voice sessions and the voice backend service
* [aps webhook](commands/webhook.md#aps-webhook)	 - Manage Webhook server
* [aps workspace](commands/workspace.md#aps-workspace)	 - Manage multi-agent workspaces

<!-- [[[end]]] -->
