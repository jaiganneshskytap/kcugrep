# kcugrep — GitHub Copilot Instructions

## What This Project Is

`kcugrep` is a **Go CLI tool** for searching nlog Elasticsearch 8.x clusters. It is a complete rewrite of `skygrep` (Python), fixing all known bugs and adding modern ES 8.x features (PIT + search_after, parallel goroutines, severity color output).

- **Module:** `github.com/kyndryl/kcugrep`
- **Go version:** 1.26.1
- **Binary name:** `kcugrep`
- **Target data:** `nlog-green-YYYY.MM.DD-*` indices on Elasticsearch 8.x

## Project Structure

```
main.go                  # Minimal — only calls cmd.Execute()
cmd/root.go              # All CLI flags, command wiring (no business logic)
internal/client/         # Elasticsearch connection & auth
internal/query/          # Query building (Bool DSL construction)
internal/search/         # Search, follow, count operations
internal/index/          # Index pattern computation from time ranges
internal/output/         # Formatting, color, JSON output
.github/skills/          # Detailed reference documentation (see below)
.github/instructions/    # Copilot scoped instructions per file type
```

## Core Conventions — Always Follow These

### Go Style
- `internal/` packages are private business logic — no CLI concerns inside them
- `cmd/` is only for flag definitions and calling `internal/` — no business logic
- `main.go` must stay minimal (it already is — keep it that way)
- All errors are returned, never `os.Exit()` from `internal/` packages
- Use `context.Context` for cancellation (signal handling, timeouts)

### Elasticsearch Client
- Package: `github.com/elastic/go-elasticsearch/v8` (v8.19.3)
- **Always** use PIT + `search_after` with `_shard_doc` tiebreaker for pagination — NEVER use scroll API (deprecated)
- Build a **new query struct for every request** — no shared mutable query state (this was BUG-04 in skygrep)
- Put `@timestamp` range, `service`, `host`, `severity`, `region` in `filter` context — NOT in `query_string`
- `query_string` is only for the user's free-text search expression
- Set `allow_leading_wildcard: false` — leading wildcards are catastrophically expensive

### nlog Index Fields
| Field | ES Name | Type | Notes |
|---|---|---|---|
| timestamp | `@timestamp` | date | Always use for sort + range filter |
| message | `message` | text | Full-text search target |
| service | `service` | keyword | Use `term` filter, not query_string |
| host | `host` | keyword | Use `term` filter |
| severity | `severity` | keyword | Values: alert, crit, err, warn, notice, info, debug |
| region | `region` | keyword | Used for cross-cluster search routing |

### Index Pattern
- Active color: **`green` only** (not red/blue — see ENG-56926)
- Pattern: `nlog-green-YYYY.MM.DD-*` per day
- Errors index: `nlog-errors-YYYY.MM.DD-*`

### CLI / Cobra
- Use `RunE` (not `Run`) so errors propagate cleanly
- Set `SilenceUsage: true` and `SilenceErrors: true` — we format our own errors
- Short flags preserved from skygrep for muscle-memory compatibility
- Use `MarkFlagsMutuallyExclusive` for conflict detection (not manual checks)

### Output
- Color coded by severity: alert/crit = bold red, err = red, warn = yellow, notice/info = white, debug = gray
- Respect `NO_COLOR` env and auto-detect pipe (disable color when stdout is not a TTY)
- `--json` outputs one JSON object per line (newline-delimited JSON)

## Skill Files (Detailed Reference)

For deep implementation details, refer to these files:

| Skill | File | When to Use |
|---|---|---|
| ES Go client setup, auth, TLS, PIT, pagination, retries | [skills/go-elasticsearch-client.md](skills/go-elasticsearch-client.md) | Any work in `internal/client/` or `internal/search/` |
| Elasticsearch query DSL, bool queries, query_string, pagination | [skills/elasticsearch-queries.md](skills/elasticsearch-queries.md) | Any work in `internal/query/` |
| nlog index naming, field mappings, cross-cluster topology | [skills/nlog-index-structure.md](skills/nlog-index-structure.md) | Any work in `internal/index/` or index pattern logic |
| Cobra CLI patterns, flag design, error handling, output | [skills/go-cli-patterns.md](skills/go-cli-patterns.md) | Any work in `cmd/` or `internal/output/` |
| skygrep bugs and what was fixed | [postmortem/skygrep-analysis.md](postmortem/skygrep-analysis.md) | Understanding why specific design decisions were made |

## On-Demand Review Prompts

Invoke these from Copilot Chat using the `/` prompt picker or by typing `#` to reference the file:

| Prompt | File | When to Use |
|---|---|---|
| Full code review | [prompts/code-review.prompt.md](prompts/code-review.prompt.md) | Deep review of any file or the whole codebase — security, idioms, UX, adaptability |
| Security audit | [prompts/security-audit.prompt.md](prompts/security-audit.prompt.md) | Security-only fast audit — credentials, TLS, injection, resource safety |
| Pre-PR check | [prompts/pre-pr-check.prompt.md](prompts/pre-pr-check.prompt.md) | Quick sanity check before committing — catch obvious bugs and invariant violations |

To invoke: open Copilot Chat → click the paperclip / attach icon → select "Prompt" → choose from the list above.

---

## What NOT to Do (Learned from skygrep Bugs)

- **Never** mutate a shared query struct across requests (BUG-04)
- **Never** use `search_after` tiebreaker that doesn't match the sort fields (BUG-03) — always use `_shard_doc`
- **Never** embed `service:`, `host:`, `severity:` inside a `query_string` — use `term` filters
- **Never** use scroll API for pagination — use PIT + search_after
- **Never** call `os.Exit()` from `internal/` packages — return errors
- **Never** use `InsecureSkipVerify: true` as a default — it must be opt-in via `--tls-skip-verify`
