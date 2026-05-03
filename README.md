# kcugrep

**Kyndryl Cloud Uplift grep** — a fast, single-binary CLI for searching nlog Elasticsearch clusters.

Built as a complete rewrite of [skygrep](skygrep_old_code/), addressing all known bugs and performance issues while adding modern ES 8.x features.

## Features

| Feature | skygrep | kcugrep |
|---|---|---|
| Language | Python 3 | Go (single static binary) |
| ES API | Deprecated scroll | PIT + search_after (ES 7.10+) |
| Pagination cursor | Broken tiebreaker | `_shard_doc` (correct) |
| Large time ranges | Serial, slow | Parallel daily goroutines |
| Auth prompt | Python 2 `raw_input()` crash | Secure terminal prompt |
| Signal handling | SIGPIPE crash on Windows | `os/signal` context cancel |
| TLS | `verify_certs=False` default | TLS 1.2+ ON by default |
| Color output | None | Severity-coded ANSI color |
| `--follow` / tail | None | 5-second poll loop |
| `--count` | None | ES Count API |
| JSON output | Broken `-V` flag | `--json` clean JSON lines |
| No-color | None | `NO_COLOR` env + pipe detection |

## Installation

### From source (requires Go 1.21+)

```bash
git clone https://github.com/kyndryl/kcugrep.git
cd kcugrep
make install
```

### Pre-built binaries

Download from GitHub Releases:
```bash
# macOS (Apple Silicon)
curl -Lo kcugrep https://github.com/kyndryl/kcugrep/releases/latest/download/kcugrep-darwin-arm64
chmod +x kcugrep && mv kcugrep /usr/local/bin/

# macOS (Intel)
curl -Lo kcugrep https://github.com/kyndryl/kcugrep/releases/latest/download/kcugrep-darwin-amd64
chmod +x kcugrep && mv kcugrep /usr/local/bin/

# Linux
curl -Lo kcugrep https://github.com/kyndryl/kcugrep/releases/latest/download/kcugrep-linux-amd64
chmod +x kcugrep && mv kcugrep /usr/local/bin/
```

## Usage

```
kcugrep [flags] [SEARCH_CONTEXT]
```

### Authentication

Credentials are resolved in this order:
1. `KCUGREP_USER` / `KCUGREP_PASSWORD` environment variables
2. `--user` / `--password` flags
3. Interactive terminal prompt (if connection returns 401)

```bash
# Using environment variables (recommended)
export KCUGREP_USER=myuser
export KCUGREP_PASSWORD=mypassword
kcugrep --env prod "timeout"
```

### Flags

#### Connection
| Flag | Short | Default | Description |
|---|---|---|---|
| `--env` | `-e` | `prod` | Environment: `prod`, `test`, `integ` |
| `--url` | `-u` | | Override URL (mutually exclusive with `--env`) |
| `--user` | `-U` | | Username |
| `--password` | `-P` | | Password |
| `--tls-skip-verify` | | `false` | Skip TLS cert verification (insecure) |

#### Search Scope
| Flag | Short | Default | Description |
|---|---|---|---|
| `--service` | `-s` | | Filter by service (repeatable) |
| `--host` | `-H` | | Filter by hostname (repeatable) |
| `--severity` | `-S` | | Filter by severity level (repeatable) |
| `--region` | `-r` | | Filter by region (also selects CCS cluster) |
| `--start` | `-b` | `-1h` | Start time (see Time Formats) |
| `--end` | `-B` | now | End time |
| `--sort` | | `asc` | Sort order: `asc` or `desc` |
| `--fields` | | all | Comma-separated `_source` fields to return |
| `--page-size` | | `500` | Hits per PIT page |

#### Modes
| Flag | Short | Description |
|---|---|---|
| `--follow` | `-f` | Tail logs in real-time (polls every 5s) |
| `--count` | `-c` | Print matching record count (uses Count API) |
| `--json` | `-j` | Output raw JSON lines instead of formatted text |
| `--no-color` | | Disable ANSI color output |
| `--debug` | `-d` | Enable debug logging to stderr |

> `--follow` and `--count` are mutually exclusive.

### Time Formats

| Format | Example | Description |
|---|---|---|
| Short relative | `-1h`, `-30m`, `-7d`, `-2w` | Offset from now (m=min, h=hour, d=day, w=week) |
| Natural language | `"5 minutes ago"`, `"2 hours ago"`, `"7 days ago"`, `"1 month ago"` | Human-readable offset |
| Keywords | `today`, `yesterday` | Start of day UTC |
| Date | `2024-01-15` | Start of day UTC |
| US date | `03-20-2018`, `03/20/2018` | MM-DD-YYYY |
| DateTime | `2024-01-15T08:00:00` | Exact UTC timestamp |
| DateTime + TZ | `2024-01-15T08:00:00PDT` | With timezone (PST/PDT/MST/MDT/CST/CDT/EST/EDT) |
| RFC3339 | `2024-01-15T08:00:00Z` | Full RFC3339 |

### Examples

```bash
# Search the last hour on prod for "login failed" on the auth service
kcugrep --env prod --service auth --severity error "login failed"

# Tail payment service logs in real-time
kcugrep --env prod --service payment --follow

# Count all critical errors in the last week
kcugrep --env prod --start -7d --severity crit,alert --count

# Search a specific date range across multiple services
kcugrep --env test \
  --start 2024-01-01 \
  --end 2024-01-07 \
  --service "auth,payment,gateway" \
  "connection refused"

# EU region via cross-cluster search
kcugrep --env prod --region eu-west --service api "503"

# Raw JSON output, piped to jq
kcugrep --env prod --severity error --json | jq .message

# Disable color (e.g. in CI)
NO_COLOR=1 kcugrep --env prod "deployment"
```

## Severity Colors

| Severity | Color |
|---|---|
| `alert`, `crit`, `critical`, `error`, `err` | Bold red |
| `warn`, `warning` | Yellow |
| `notice`, `info` | White |
| `debug` | Gray |

Color is automatically disabled when:
- `NO_COLOR` env var is set (any value)
- stdout is piped/redirected (not a terminal)
- `--no-color` flag is passed

## Architecture

```
kcugrep/
├── main.go                    # Entry point, version injection
├── cmd/
│   └── root.go                # Cobra CLI, flag parsing, orchestration
├── internal/
│   ├── client/
│   │   └── elastic.go         # ES connection, auth, TLS, retry
│   ├── query/
│   │   └── builder.go         # ES Query DSL builder, time slicing
│   ├── index/
│   │   └── pattern.go         # Index pattern builder, CCS prefixes
│   ├── search/
│   │   └── search.go          # PIT pagination, parallel search, follow, count
│   └── output/
│       └── formatter.go       # Human/JSON formatting, color output
├── .github/
│   ├── skills/                # Development knowledge base
│   └── postmortem/            # skygrep analysis
├── skygrep_old_code/          # Archived original Python implementation
├── go.mod
├── go.sum
└── Makefile
```

## Building

```bash
# Current platform
make build

# All platforms
make cross

# Run tests
make test

# Full cycle (tidy, lint, test, build)
make all
```

## Migration from skygrep

| skygrep flag | kcugrep flag | Notes |
|---|---|---|
| `-s SERVICE` | `--service SERVICE` | |
| `-H HOST` | `--host HOST` | |
| `-S SEVERITY` | `--severity SEVERITY` | |
| `-r REGION` | `--region REGION` | |
| `-b TIME` | `--start TIME` | Relative syntax supported |
| `-B TIME` | `--end TIME` | |
| `-U USER` | `--user USER` | |
| `-e ENV` | `--env ENV` | |
| `-u URL` | `--url URL` | |
| `-V` | `--json` | Renamed for clarity |
| `-f` | `--follow` | New feature |
| `-c` | `--count` | New feature |

## Requirements

- Go 1.21+ (for building from source)
- VPN access to Skytap internal Elasticsearch clusters
- Elasticsearch 8.x (Kibana 8.19.9 confirmed)
