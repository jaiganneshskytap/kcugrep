# Skill: nlog Index Structure & Field Mappings

> **Source:** Derived from skygrep source code analysis and Elasticsearch conventions  
> **Applies to:** kcugrep — understanding the target data model  
> **Last Updated:** 2026-03-29

---

## Table of Contents

1. [Index Naming Convention](#1-index-naming-convention)
2. [Field Mappings](#2-field-mappings)
3. [Cross-Cluster Search Topology](#3-cross-cluster-search-topology)
4. [Errors Index](#4-errors-index)
5. [Index Pattern Construction Rules](#5-index-pattern-construction-rules)

---

## 1. Index Naming Convention

nlog indices follow the pattern:

```
nlog-{color}-{YYYY.MM.DD}-{shard_suffix}
```

| Component | Values | Notes |
|---|---|---|
| `nlog` | Fixed prefix | All log indices start with `nlog` |
| `{color}` | `green` (primary) | Previously `red`, `green`, `blue` were used for zero-downtime reindexing. Now only `green` is active due to reindexing & aliasing. |
| `{YYYY.MM.DD}` | Date string | One index per day (time-series pattern) |
| `{shard_suffix}` | Numeric or wildcard | Shard identifier (matched with `-*` in queries) |

### Examples

```
nlog-green-2026.03.29-000001     # Specific shard for March 29, 2026
nlog-green-2026.03.29-*          # All shards for March 29
nlog-green-2026.03.*             # All days in March 2026
nlog-errors-2026.03.29-*         # Error-only index for March 29
```

### Historical Context

- Previously three "colors" (red, green, blue) existed for zero-downtime index mapping changes
- Elastic's [reindexing with aliasing](https://www.elastic.co/blog/changing-mapping-with-zero-downtime) made multi-color unnecessary
- **ENG-56926:** Including all 3 colors was overloading the search time range — reduced to `green` only
- The `errors` color/type exists separately with longer data retention

---

## 2. Field Mappings

### Core Fields (Used in Output Templates)

| Field | ES Field Name | Type | Description | Used In |
|---|---|---|---|---|
| Timestamp | `@timestamp` | `date` | When the log event occurred (ISO 8601 / epoch) | Sort, time range filter, output |
| Message | `message` | `text` | The log message body (full-text searchable) | Main search target, output |
| Service | `service` | `keyword` | Service name (e.g., `wfe`, `nexus`, `kubelet`) | Filter, output, search_after tiebreaker |
| Host | `host` | `keyword` | Hostname that generated the log | Filter, output |
| Severity | `severity` | `keyword` | Syslog severity level | Filter, output, color coding |
| Region | `region` | `keyword` | Datacenter/region identifier | Filter, output, CCS routing |
| Process ID | `procid` | `keyword` | Process ID of the logging process | Output |
| Message ID | `msgid` | `keyword` | Syslog message ID | Output |
| Structured Data | `structured_data` | `text`/`keyword` | Syslog structured data section | Output |
| Context | `ctx` | `text` | Context string (tokenized on `/` in some envs) | Filter |
| Facility | `facility` | `keyword` | Syslog facility (e.g., `security/authorization`) | Advanced search |

### Severity Values

| Value | Level | Description | Color in kcugrep |
|---|---|---|---|
| `alert` | 1 | Action must be taken immediately | Bold Red |
| `crit` | 2 | Critical conditions | Bold Red |
| `err` | 3 | Error conditions | Red |
| `warn` | 4 | Warning conditions | Yellow |
| `notice` | 5 | Normal but significant conditions | White |
| `info` | 6 | Informational messages | White |
| `debug` | 7 | Debug-level messages | Gray |

### Field Types and Querying

| Field Type | Can Filter With | Can Full-Text Search | Notes |
|---|---|---|---|
| `keyword` | `term`, `terms`, `wildcard` | No (exact match only) | service, host, severity, region |
| `text` | No (use `match`/`query_string`) | Yes | message, structured_data |
| `date` | `range` | No | @timestamp |

**Key insight for kcugrep:** Service, host, severity, and region are `keyword` fields — they should be filtered with `term` queries in the `filter` context (cacheable, fast), NOT embedded in the `query_string` like skygrep does.

---

## 3. Cross-Cluster Search Topology

### Known Regions and Cluster Mapping

| Region(s) | Cluster | Search Syntax | Notes |
|---|---|---|---|
| `tuk1m1`, `tuk6m1`, `tuk5m1`, `tuk5r1` | **Primary cluster** | `nlog-green-*` (no prefix) | tuk5m1 and tuk5r1 are in the same cluster |
| Other regions (e.g., `lon1r1`) | **Remote clusters** | `<region>:nlog-green-*` | Accessed via cross-cluster search through primary |
| All regions | Primary + all remote | `nlog-green-*,*:nlog-green-*` | Default when no region is specified |

### CCS Syntax

```
# Primary cluster only (no prefix)
nlog-green-2026.03.29-*

# Single remote cluster
lon1r1:nlog-green-2026.03.29-*

# All remote clusters (wildcard)
*:nlog-green-2026.03.29-*

# Primary + all remote (default for no --region flag)
nlog-green-2026.03.29-*,*:nlog-green-2026.03.29-*
```

### Environment Endpoints

| Environment | URL | Default |
|---|---|---|
| `prod` | `https://kibana.prod.skytap.com/elasticsearch` | Yes |
| `test` | `https://kibana.test.skytap.com/elasticsearch` | No |
| `integ` | `https://kibana.integ.skytap.com/elasticsearch` | No |

---

## 4. Errors Index

A separate index with **longer data retention** but **only** `err` and `crit` severity logs.

```
nlog-errors-{YYYY.MM.DD}-*
```

### When to Use

- Long time range searches where only errors matter
- Historical investigations (errors index retained longer than full nlog)
- Faster searches (smaller dataset)

### Accessing

- `--errors-index` flag in skygrep
- Overrides the `green` color to `errors` in index pattern construction
- All cross-cluster search rules apply the same way

---

## 5. Index Pattern Construction Rules

### Algorithm (Ported from skygrep, with optimizations)

Given `start_time` and `end_time`:

```
1. Compute all dates between start_time.date() and end_time.date()
2. For each date:
   a. If the date is day 1 of a month AND end_date >= last day of that month:
      → Use month wildcard: YYYY.MM.*
      → Skip to first day of next month
   b. Otherwise:
      → Use day pattern: YYYY.MM.DD-*
      → Advance to next day
3. For each suffix, combine with color and region prefix
4. Join all patterns with commas
```

### Examples

| Time Range | Generated Pattern |
|---|---|
| Last 30 seconds | `nlog-green-2026.03.29-*` |
| March 28-29 | `nlog-green-2026.03.28-*,nlog-green-2026.03.29-*` |
| March 1-31 | `nlog-green-2026.03.*` |
| Feb 15 - March 15 | `nlog-green-2026.02.15-*,...,nlog-green-2026.02.28-*,nlog-green-2026.03.01-*,...,nlog-green-2026.03.15-*` |
| All of February + partial March | `nlog-green-2026.02.*,nlog-green-2026.03.01-*,...,nlog-green-2026.03.15-*` |

### With Region (No region → search everywhere)

```
# No region: primary + all remote
nlog-green-2026.03.29-*,*:nlog-green-2026.03.29-*

# Region tuk1m1: primary only
nlog-green-2026.03.29-*

# Region lon1r1: remote only
lon1r1:nlog-green-2026.03.29-*
```

### Default Output Template

```
----------------------------------------------------------------------
$timestamp $region:$host $service $severity $procid $msgid $structured_data $message
```

Fields are sourced directly from `_source` in the Elasticsearch response. The `@timestamp` field is aliased to `timestamp` for template compatibility.

---

## _source Filtering for kcugrep

Only request the fields we actually use in output:

```json
{
  "_source": [
    "@timestamp",
    "message",
    "service",
    "host",
    "severity",
    "region",
    "procid",
    "msgid",
    "structured_data",
    "ctx",
    "facility"
  ]
}
```

This reduces network transfer and JSON parsing overhead, especially for large result sets. Skygrep retrieves the entire `_source` — kcugrep will be more efficient.
