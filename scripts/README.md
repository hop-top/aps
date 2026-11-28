# APS Helper Scripts

Utility scripts to help with common APS tasks.

## Setup Scripts

Both scripts create a uma-hosted message service (`aps service add --type uma`).
Secrets are stored in the profile's secret store and bound as `secret:NAME`;
they are never echoed, never put on a command line and never logged.

### `setup-messenger.sh`
Dispatcher over the providers: Telegram, Slack, Discord and mail.

```bash
# Interactive
./scripts/setup-messenger.sh

# Non-interactive: values from flags, secrets from the environment
SLACK_BOT_TOKEN=... SLACK_SIGNING_SECRET=... ./scripts/setup-messenger.sh \
  --yes --type slack --profile my-agent --name team-chat \
  --opt team_id=T0123ABCD --opt bot_user_id=U0BOT0001 --allowed-channel C01ABC2DEF
```

**What it does:**
1. Offers `aps migrate services` when a service uses a retired adapter
2. Selects or creates the profile
3. Prompts for the provider's required options, allowlist and secrets
4. Stores secrets with `aps profile secret set` (value on stdin; the configured
   `secrets.backend` is used), then
   runs `aps service add`, `aps service status` and `aps service test`
5. Prints the webhook URL, or says that `aps serve` runs the receiver
   (Telegram polling, Discord gateway, all mail)

**Options:** `--type telegram|slack|discord|email`, `--adapter` (email:
`imap.mail`, `smtp.mail`, `google.mail`, `microsoft.mail`), `--profile`,
`--name`, `--action`, `--reply`, `--opt KEY=VALUE` (repeatable),
`--allowed-chat|channel|guild|sender`, `--base-url`, `--force`,
`--no-store-secrets`, `--set-webhook` (Telegram), `--migrate`, `--start`,
`--yes`, `--help`.

**Secrets:** read without echo from the terminal, or, non-interactively, from
the environment variable `NAME` or the file named by `NAME_FILE`. A secret
already in the profile store is kept. With `--no-store-secrets` nothing is
stored: manage the secrets yourself under the same names
(`aps profile secret set <profile> <NAME>`).

| Provider | Secrets | Docs |
| --- | --- | --- |
| Telegram | `TELEGRAM_BOT_TOKEN`; `TELEGRAM_WEBHOOK_SECRET_TOKEN` (generated) | `docs/user/uma-telegram.md` |
| Slack | `SLACK_BOT_TOKEN`, `SLACK_SIGNING_SECRET` | `docs/user/messengers.md` |
| Discord | `DISCORD_BOT_TOKEN`; `DISCORD_PUBLIC_KEY` (interactions) | `docs/DISCORD_SETUP.md` |
| Mail | `IMAP_PASSWORD`, `SMTP_PASSWORD`, or the Google/Microsoft OAuth bindings | `docs/user/uma-mail.md` |

Teams, SMS and WhatsApp: see `docs/user/messengers.md`.

---

### `setup-telegram.sh`
Shortcut for `setup-messenger.sh --type telegram`; same options.

```bash
./scripts/setup-telegram.sh
./scripts/setup-telegram.sh --yes --profile my-agent --opt bot_username=my_bot --opt receive=polling
```

---

## Testing Scripts

### `test-stories.sh`
Run all Go tests referenced in the user story documentation.

```bash
# Run all story tests
./scripts/test-stories.sh

# Run tests for specific stories
./scripts/test-stories.sh 001 003 005

# List tests without running
./scripts/test-stories.sh --list
```

**What it does:**
- Parses all files in `docs/stories/*.md`
- Extracts test function names from the "## Tests" sections
- Groups tests by Go package
- Runs them with `go test -run`
- Provides a summary of pass/fail

**Useful for:**
- Verifying story implementations
- Running subset of tests by story
- CI/CD integration

---

### `check-links.sh`
Validate documentation links and test file references.

```bash
./scripts/check-links.sh
```

**Checks:**
1. Markdown links in `docs/**/*.md` and the docs-site pages
   (`site/src/content/docs/**/*.md`, `*.mdx`), using `lychee` in one run;
   failed URLs are re-checked after 20s/40s/80s waits and reported only if
   they fail every attempt (`LINK_CHECK_RETRY_WAITS="..."` overrides; empty
   disables)
2. Docs-site routes: every root-relative link in a site page
   (`/guides/isolation/`) resolves to a content page or `public/` asset,
   and every sidebar `slug` / `autogenerate` directory in
   `site/astro.config.*` exists (lychee cannot check these without
   loosening the `docs/` checks)
3. Referenced test files exist

### `check-site-commands.sh`
Check `aps ...` examples in fenced bash blocks of site pages against the
command tree (`go run ./internal/tools/climd --paths`): the command path and
each flag before a `--` separator must exist. `aps <profile> [-- cmd]`
shorthand is accepted. Opt out for one line with a trailing
`# docs-check: skip`. Run by `make lint-docs`.

```bash
./scripts/check-site-commands.sh
```

### `test-check-links.sh`, `test-check-site-commands.sh`
Offline tests (stub `lychee`, fixture command tree) for the two scripts
above. Run by `make test-scripts`.

### `test-setup-messenger.sh`, `test-setup-telegram.sh`
Offline tests of the setup scripts: a stub `aps` (and `curl`) on PATH, a
throwaway HOME/XDG/data dir per case, assertions on the `aps` calls and the
stored secrets, and that no secret reaches argv or output. Shared harness:
`test-setup-common.sh`. Run by `make test-scripts`.

**Useful for:**
- Documentation maintenance
- Pre-commit validation
- CI/CD checks

---

## Quick Messenger Setups

### Telegram (Recommended for First-Time Users)
```bash
./scripts/setup-telegram.sh
```

### Quick Slack
```bash
./scripts/setup-messenger.sh --type slack
```

### Quick Discord
```bash
./scripts/setup-messenger.sh --type discord
```

### Quick Mail
```bash
./scripts/setup-messenger.sh --type email --adapter imap.mail
```

### All Options (One Command)
```bash
TELEGRAM_BOT_TOKEN=... ./scripts/setup-messenger.sh \
  --type telegram \
  --profile my-agent \
  --name my-telegram \
  --opt bot_username=my_bot \
  --yes
```

---

## Common Workflows

### Setup a New Telegram Integration
```bash
./scripts/setup-telegram.sh
aps service status telegram-support
```

### Replace an Existing Service
```bash
./scripts/setup-messenger.sh --type telegram --profile existing-profile --name my-telegram --force
```

### Move Services Off a Retired Adapter
```bash
aps migrate services --dry-run
aps migrate services --backup
```
The setup script offers this when it finds such services.

### Test a Story Implementation
```bash
./scripts/test-stories.sh 050  # Test story 050
```

### Pre-commit Documentation Check
```bash
./scripts/check-links.sh  # Verify all docs are correct
```

---

## Script Development Guide

All scripts follow consistent patterns:

1. **Plain output** — no colors; prompts go to stderr
2. **Error Handling** — `set -euo pipefail` for safety; bash 3.2 compatible
3. **Helper Functions** — Reusable `prompt`, `ask`, `secret` functions
4. **Logging** — Clear progress messages for users
5. **Flexibility** — Support both interactive and non-interactive modes

### Adding a New Setup Script

If you need to create a new setup script:

1. Copy pattern from `setup-messenger.sh` and its test, `test-setup-messenger.sh`
2. Use the helper functions (`prompt`, `ask`, `secret`)
3. Add `--help` option for documentation
4. Test both interactive and flag-based modes
5. Add to this README

See `setup-messenger.sh` for the structure (flags, `--yes`, secrets).

---

## Troubleshooting Scripts

### "Permission denied"
```bash
chmod +x scripts/*.sh
```

### Script hangs on prompt
Press `Ctrl+C` to cancel and start over.

### "Command not found" errors
```bash
# Ensure aps CLI is installed and in PATH
go install ./cmd/aps
export PATH=$PATH:$(go env GOPATH)/bin

# Then retry
./scripts/setup-messenger.sh
```

### Messenger setup fails silently
```bash
# Do not use `bash -x`: it prints secret values.
# Check prerequisites manually
aps --version
aps profile list
```

---

## Integration with CI/CD

### GitHub Actions Example
```yaml
name: Validate Docs
on: [push]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v3
      - run: ./scripts/check-links.sh
      - run: ./scripts/test-stories.sh
```

### Pre-commit Hook
```bash
#!/bin/bash
# .git/hooks/pre-commit
./scripts/check-links.sh || exit 1
```

---

## Performance Notes

- **`setup-telegram.sh`**, **`setup-messenger.sh`** — <10 seconds (prompting time excluded)
- **`test-stories.sh`** — Varies by test count (~30 seconds for ~50 tests)
- **`check-links.sh`** — <5 seconds (faster if `lychee` installed)

---

## Contributing

When adding new scripts:
1. Follow the existing style and patterns
2. Add comprehensive help text (`--help`)
3. Support both interactive and CLI flag modes
4. Test on both Linux and macOS
5. Update this README with usage instructions
