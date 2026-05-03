# Skygrep - Codebase Understanding

## Overview

**Skygrep** (v0.71) is a **command-line log search tool** built by Skytap. It acts as a `grep`-like interface for querying **nlog** (Skytap's centralized logging system) backed by **Elasticsearch**. Think of it as "`grep` for Skytap infrastructure logs" — it lets engineers search across distributed log data from the terminal without needing to use Kibana's web UI.

---

## What Problem Does It Solve?

Skytap operates infrastructure across multiple regions and services. Logs from all of these are centralized into Elasticsearch clusters (accessed via Kibana endpoints). Skygrep provides a fast, scriptable, terminal-native way to:

- Search logs across **prod**, **test**, and **integ** environments
- Filter by **service, host, severity, region, context string**
- Specify flexible **time ranges** (e.g., "3 days ago", "March 15")
- **Follow** logs in real-time (like `tail -f`)
- Use **Lucene query syntax** for advanced searches
- Return raw JSON or formatted human-readable output

---

## Architecture & How It Works

### High-Level Flow

```
User CLI Input
     │
     ▼
┌─────────────────┐
│  Argument Parser │  (argparse)
│  & Validation    │
└────────┬────────┘
         │
         ▼
┌─────────────────┐
│ SkytapServiceQuery │  Builds Lucene query string from filters
│ (Query Builder)    │  (service, host, severity, region, ctx)
└────────┬───────────┘
         │
         ▼
┌─────────────────┐
│    SkyGrep       │  Connects to Elasticsearch, executes search
│ (ES Client)      │  Handles pagination, output formatting
└────────┬────────┘
         │
         ▼
┌─────────────────┐
│  Elasticsearch   │  Kibana/ES clusters (prod/test/integ)
│  Cluster(s)      │  Index pattern: nlog-{color}-{date}
└─────────────────┘
```

### File Structure

```
skygrep-testing/
├── skygrep              # Main executable script (Python 3, 547 lines)
├── setup.py             # Package configuration (pip-installable)
├── skygrep.1.md         # Man page documentation (markdown)
└── skygrep.egg-info/    # Auto-generated package metadata
    ├── PKG-INFO
    ├── SOURCES.txt
    ├── requires.txt
    ├── dependency_links.txt
    ├── not-zip-safe
    └── top_level.txt
```

> **Note:** The entire tool is a **single Python script** (`skygrep`) — there are no modules or packages. It's distributed as a pip-installable script.

---

## Key Components (Code Walkthrough)

### 1. Constants & Configuration (Lines 19–91)

| Constant | Purpose |
|---|---|
| `ENVIRONMENTS` | Maps `prod`/`test`/`integ` to their Kibana Elasticsearch URLs |
| `QUERY_BODY` | Template Elasticsearch query using `bool` → `must` (query_string) + `filter` (time range) |
| `DEFAULT_TEMPLATE_NEW` | Output format: `$timestamp $region:$host $service $severity $procid $msgid $structured_data $message` |
| `DEFAULT_TEMPLATE_SEP` | Visual separator line between log entries |
| `MAX_SINGLE_QUERY_ELASTICSEARCH_RESULTS` | 10,000 — Elasticsearch's per-query limit |
| `SEARCH_TIMEOUT` | 600 seconds (10 minutes) |

### 2. `SkytapServiceQuery` Class (Lines 103–152)

**Purpose:** Builds a Lucene query string from user-provided filters.

- Takes parsed CLI arguments (service, host, severity, region, context string, expression)
- Constructs a Lucene query by `AND`-ing filters together
- Handles special character escaping for Elasticsearch
- Context string (`--ctx`) gets special treatment: slashes are replaced with spaces and custom escaping is applied

**Example output:** `"my search term" AND service:wfe AND severity:err AND region:tuk1m1`

### 3. Index Pattern Builder (Lines 154–189)

**Purpose:** Constructs the correct Elasticsearch index pattern based on time range and region.

- **Index naming convention:** `nlog-{color}-{YYYY.MM.DD}-*` (color = `green` currently)
- **Optimization:** If an entire month is within the search range, uses `YYYY.MM.*` instead of individual days
- **Multi-region support:**
  - Local regions (`tuk1m1`, `tuk6m1`, `tuk5m1`, `tuk5r1`) → search primary cluster only
  - Specific remote region → uses cross-cluster search syntax (`region:nlog-...`)
  - No region specified → searches primary (`''`) + all remote clusters (`*:`)
- **Errors index:** Can search `nlog-errors-*` instead (longer retention, only err/crit)

### 4. `SkyGrep` Class (Lines 191–390)

The core engine of the tool.

#### Connection Management (`get_es_connection`, `get_es_connection_with_auth`)
- Connects to Elasticsearch with optional LDAP authentication
- Tests connection with `es.info()`
- Falls back to interactive credential prompting if 401 is returned
- 3 retries for authentication failures
- 11-minute timeout per connection

#### `query_body()` (Lines 250–258)
- Populates the `QUERY_BODY` template with:
  - Time range (epoch milliseconds)
  - Lucene query string
  - Optional OR default operator

#### `search()` (Lines 260–361)
The main search method with sophisticated pagination:

1. **Standard search:** If `result_size <= 10,000`, single ES query
2. **Pagination via `search_after`:** For >10,000 results, recursively calls itself using Elasticsearch's `search_after` API with `@timestamp` + `host` as sort tiebreakers
3. **Scroll search (hidden flag):** Uses `elasticsearch.helpers.scan()` for bulk data processing (not for interactive use)
4. **Output formatting:**
   - Verbatim mode (`-V`): raw JSON per hit
   - Normal mode: applies template substitution (`$timestamp`, `$host`, `$message`, etc.)
   - Fallback template if a field is missing from the log entry
5. **Error handling:** Catches shard failures, invalid queries (leading wildcards), transport errors

#### `count()` (Lines 363–369)
- Uses Elasticsearch's `_count` API instead of `_search`
- Returns just the number of matching logs (lighter operation)

#### `follow()` (Lines 371–381)
- Implements `tail -f`-like behavior
- Polls every 5 seconds, querying from `last_timestamp` to `now`
- Resets result_size each iteration
- Exits cleanly on Ctrl+C

### 5. `main()` Function (Lines 384–547)

**Argument parsing and orchestration:**

1. **Parses 20+ CLI arguments** organized into groups:
   - Generic (help, version)
   - Date range (`-s`, `-e`, `-d`, `-f`)
   - Query filters (`-Y` service, `-H` host, `-C` context, `-S` severity, `-R` region)
   - Advanced (`-A` advanced mode, `--default-or`, `--errors-index`, `--index-pattern`, `-V` verbatim, `--result-size`, `--scroll-search`)

2. **Validates conflicting options:**
   - `--url` vs `--environment`
   - `--day` vs `--start-time`/`--end-time`/`--follow`
   - `--follow` vs `--day`/`--end-time`
   - `--index-pattern` vs `--errors-index`

3. **Date parsing:** Uses `dateparser` library for natural language time expressions with UTC timezone

4. **Logging:** Writes ES traces to `~/.skygrep_es_trace.log` and warnings to `~/.skygrep.log`

5. **Dispatches** to either `follow()`, `count()`, or `search()`

---

## Dependencies

| Package | Version | Purpose |
|---|---|---|
| `elasticsearch` | 7.10.1 | Elasticsearch Python client |
| `dateparser` | 1.1.1 | Natural language date/time parsing |
| `urllib3` | 1.23 | HTTP library (ES transport) |
| `chardet` | <3.0.3 | Character encoding detection |

**Python:** >= 3.5

---

## Build & Installation

Skygrep is a `setuptools`-based Python package:

```bash
# Install from local source
pip install .

# Install from GitHub (SSH)
pip install git+ssh://git@github.com/skytap/skygrep.git

# Install from GitHub (HTTPS)
pip install git+https://github.com/skytap/skygrep.git
```

The `setup.py` registers `skygrep` as a CLI script (`scripts=['skygrep']`), so after installation, the `skygrep` command is available system-wide.

---

## Usage Examples

```bash
# Basic: search prod logs from last 30 seconds
skygrep "error message"

# Search test environment, specific service, custom time range
skygrep -E test --service wfe -s "3 days ago" -e "1 day ago" "health"

# Search error-only index (longer retention)
skygrep --errors-index -s "5 hours ago" "kube"

# Follow logs in real-time
skygrep -s "10 minutes ago" --follow "GET"

# Advanced Lucene query with AND/OR logic
skygrep -A 'message:"Unknown MySQL server host" AND region:(tuk1m1 OR lon1r1) AND NOT service:nexus'

# Count matching logs (no output text)
skygrep -c -s "1 hour ago" --service wfe "timeout"

# Raw JSON output
skygrep -V -s "5 minutes ago" "critical error"

# Search specific region
skygrep -R tuk1m1 -s "1 hour ago" "disk full"

# Custom Elasticsearch URL (e.g., Jenga stacks)
skygrep -U "https://my-es-cluster:9200" "search term"
```

---

## Key Design Decisions

1. **Single-file architecture:** The entire tool is one Python script for simplicity and easy distribution.
2. **Lucene query strings:** Leverages Elasticsearch's native query syntax for power users (`-A` flag).
3. **Auto-escaping by default:** Special characters are escaped automatically; advanced mode (`-A`) passes queries raw.
4. **Pagination via `search_after`:** Handles >10,000 result sets by recursively fetching in batches, avoiding the scroll API for interactive use.
5. **Cross-cluster search:** Supports querying remote Elasticsearch clusters using the `region:` prefix syntax.
6. **Smart index patterns:** Optimizes date-based index selection (whole-month wildcards vs per-day).
7. **Graceful degradation:** Falls back to simpler output templates when log fields are missing.

---

## Elasticsearch Query Structure

The tool constructs queries using Elasticsearch's **Bool Query** DSL:

```json
{
  "query": {
    "bool": {
      "must": {
        "query_string": {
          "analyze_wildcard": true,
          "default_operator": "AND",
          "allow_leading_wildcard": false,
          "query": "<lucene_query>"
        }
      },
      "filter": {
        "range": {
          "@timestamp": {
            "gte": "<epoch_ms>",
            "lte": "<epoch_ms>",
            "format": "epoch_millis"
          }
        }
      }
    }
  },
  "sort": { "@timestamp": { "order": "asc" } }
}
```

Results are always sorted by timestamp ascending (oldest first).

---

## Environment Endpoints

| Environment | Elasticsearch URL |
|---|---|
| **prod** (default) | `https://kibana.prod.skytap.com/elasticsearch` |
| **test** | `https://kibana.test.skytap.com/elasticsearch` |
| **integ** | `https://kibana.integ.skytap.com/elasticsearch` |

---

## Log File Fields

Based on the output template, nlog entries contain these fields:

| Field | Description |
|---|---|
| `@timestamp` / `timestamp` | Log event time |
| `region` | Datacenter/region identifier |
| `host` | Hostname that generated the log |
| `service` | Service name (e.g., `wfe`, `nexus`) |
| `severity` | Log level (`alert`, `crit`, `err`, `warn`, `notice`, `info`, `debug`) |
| `procid` | Process ID |
| `msgid` | Message ID |
| `structured_data` | Structured syslog data |
| `message` | The actual log message text |
| `ctx` | Context string (tokenized on `/`) |
| `facility` | Syslog facility (e.g., `security/authorization`) |
