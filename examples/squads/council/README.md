# Council Squad Example

A three-seat advisory team inspired by the multi-frontier-model "Council" pattern
(popularized by [@theo](https://x.com/theo)): summon independent seats backed by
Anthropic, OpenAI, and Google models in parallel to surface blind spots, challenge
framing, and avoid single-model bias.

Each seat runs as an isolated `aps` profile under a shared `enabling` squad (`council`).
Because every seat runs in parallel under its own profile, credentials stay separated
and no model anchors on another model's answer.

## Seats

| Profile ID | Provider | Configured `runner` | Focus |
|---|---|---|---|
| `council-anthropic` | Anthropic | `claude -p` | Tradeoff analysis, edge cases, second-order risks |
| `council-openai` | OpenAI | `codex exec` | Framing critique, failure modes, concrete alternatives |
| `council-google` | Google | `gemini -p` | Broad systems synthesis, conventions, overlooked options |

All three profiles carry `roles: [evaluator, auditor]`, `squads: [council]`,
`isolation.level: process`, declarative `runner` config, `llm` metadata, and
read/analyze/review scope metadata.

## Files

- `profiles/council-anthropic.aps-profile.yaml` — Anthropic seat bundle
- `profiles/council-openai.aps-profile.yaml` — OpenAI seat bundle
- `profiles/council-google.aps-profile.yaml` — Google seat bundle
- `squad.yaml` — squad manifest (`id: council`, `type: enabling`, `domain: advisory`,
  persisted `scope` and `exit_condition`)
- `scripts/setup.sh` — thin wrapper around `aps squad import`
- `scripts/summon.sh` — thin caller-layer wrapper around `aps squad run` adding `--frame`

## Setup

Import the entire squad and all three member profiles in one command:

```bash
aps squad import examples/squads/council
```

Re-import after editing bundle files with `--force` (or preview with `--dry-run`):

```bash
aps squad import --dry-run examples/squads/council
aps squad import --force examples/squads/council
```

Verify the installed team and topology checklist:

```bash
aps profile list --squad council
aps squad show council
aps squad check
```

### Credentials

Profile bundles intentionally omit secrets. If your CLIs or native `aps chat`
authenticate via API keys rather than interactive login, add the matching key to each
profile's `secrets.env` (`0600`) under `$APS_DATA_PATH/profiles/<id>/secrets.env`:

- `council-anthropic`: `ANTHROPIC_API_KEY=...`
- `council-openai`: `OPENAI_API_KEY=...`
- `council-google`: `GEMINI_API_KEY=...`

Confirm injected variables with `aps env council-anthropic`.

## Summoning the Council

### Via CLI runners (`aps squad run`)

Preview resolved per-seat commands without executing anything:

```bash
aps squad run council --dry-run --prompt "SQLite or Postgres for a local-first CLI?"
```

Summon all three seats in parallel using each profile's declared `runner`:

```bash
aps squad run council --prompt "SQLite or Postgres for a local-first CLI?"
```

Pipe a diff or design doc from stdin and keep individual seat transcripts:

```bash
git diff main | aps squad run council --out ./council-review --prompt -
```

Summon a subset of seats or request structured JSON output:

```bash
aps squad run council --members council-anthropic,council-google --format json \
  --prompt "Review this API shape"
```

Add an opinionated blind-spot rubric on top of `aps squad run` via the wrapper script:

```bash
./scripts/summon.sh --frame "Critique this RFC for hidden failure modes"
```

### Via native LLM chat (`aps chat --squad --parallel`)

For prompt-only deliberation without external CLIs, summon all three frontier providers
natively (Anthropic, OpenAI, and Google are all registered in `aps chat`):

```bash
aps chat --squad council --parallel --once "SQLite or Postgres for a local-first CLI?"
```

## Customization

- **Update squad metadata in place:** `aps squad edit council --description "..."`
- **Export a portable bundle:** `aps squad export council --out council.tar.gz` (or
  `--archive-format yaml` for `council.squad-bundle.yaml`).
- **Update model or runner pins:** `aps profile edit council-anthropic`, or edit the
  bundle YAML and re-run `aps squad import --force examples/squads/council`.
- **Add a human chair (`aps org`):** create a `type: human` profile and point each
  seat's `reports_to` at it to inspect the team with `aps org show` / `aps org snapshot`.
