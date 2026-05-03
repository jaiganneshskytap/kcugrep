# Skill: Elasticsearch 8.x Query Patterns for Log Search

> **Source:** Official Elasticsearch 8.x documentation  
> **Verified against:** https://www.elastic.co/docs/reference/elasticsearch/rest-apis/paginate-search-results (2026-03-29)  
> **Verified against:** https://www.elastic.co/docs/api/doc/elasticsearch/operation/operation-open-point-in-time (2026-03-29)  
> **Verified against:** https://www.elastic.co/docs/api/doc/elasticsearch/operation/operation-async-search-submit (2026-03-29)  
> **Applies to:** kcugrep — a CLI tool querying nlog indices on ES 8.x clusters  
> **Last Updated:** 2026-03-29

---

## Table of Contents

1. [Bool Query DSL](#1-bool-query-dsl)
2. [Query String Syntax](#2-query-string-syntax)
3. [Time Range Filtering](#3-time-range-filtering)
4. [Pagination Strategies](#4-pagination-strategies)
5. [Source Filtering](#5-source-filtering)
6. [Index Pattern Optimization](#6-index-pattern-optimization)
7. [Cross-Cluster Search](#7-cross-cluster-search)
8. [Async Search API](#8-async-search-api)
9. [Performance Best Practices](#9-performance-best-practices)
10. [Error Handling](#10-error-handling)

---

## 1. Bool Query DSL

The Bool query is the foundation for combining multiple conditions. It has four clauses:

```json
{
  "query": {
    "bool": {
      "must": [],      // AND — contributes to relevance score
      "filter": [],    // AND — no scoring, cacheable (PREFERRED for exact matches)
      "should": [],    // OR — at least one must match (if no must/filter)
      "must_not": []   // NOT — excludes documents
    }
  }
}
```

### Key Principles

- **Use `filter` over `must` for non-scoring conditions.** Time range filters, exact field matches (service, host, severity) should all be in `filter`. This enables the shard request cache and avoids unnecessary scoring.
- **`must` is for full-text search.** The user's search expression goes in `must` (via `query_string`).
- Filters in `filter` context are **cached** at the shard level. Repeated queries with the same filters hit the cache.

### Recommended Query Structure for kcugrep

```json
{
  "query": {
    "bool": {
      "must": {
        "query_string": {
          "query": "<user_expression>",
          "analyze_wildcard": true,
          "default_operator": "AND",
          "allow_leading_wildcard": false
        }
      },
      "filter": [
        { "range": { "@timestamp": { "gte": "<start>", "lte": "<end>", "format": "strict_date_optional_time||epoch_millis" } } },
        { "term": { "service": "<service>" } },
        { "term": { "host": "<host>" } },
        { "term": { "severity": "<severity>" } },
        { "term": { "region": "<region>" } }
      ]
    }
  }
}
```

**Improvement over skygrep:** The old code embeds service/host/severity/region into the Lucene `query_string` (e.g., `"error" AND service:wfe AND severity:err`). Using separate `term` filters in `filter` context is:
- More cacheable
- More efficient (no query parsing overhead)
- Less error-prone (no escaping issues for field values)

---

## 2. Query String Syntax

The `query_string` query parses a Lucene-syntax string. Relevant settings:

| Parameter | Value | Reason |
|---|---|---|
| `analyze_wildcard` | `true` | Allows `*` and `?` in query strings |
| `default_operator` | `"AND"` | Multiple terms require all to match (safer default for log search) |
| `allow_leading_wildcard` | `false` | Prevents `*foo` patterns which are extremely expensive |
| `default_field` | `"message"` | Target the message field by default (avoids searching all fields) |
| `lenient` | `true` | Tolerates type mismatches without failing the query |

### Special Characters That Need Escaping

```
+ - = && || > < ! ( ) { } [ ] ^ " ~ * ? : \ /
```

In non-advanced mode, kcugrep should escape these automatically. In advanced mode (`-A`), pass the raw string.

### Lucene Syntax Reference

| Syntax | Example | Meaning |
|---|---|---|
| Simple term | `error` | Contains "error" |
| Phrase | `"connection refused"` | Exact phrase |
| Field-specific | `service:wfe` | Field equals value |
| Wildcard | `host:web*` | Wildcard match |
| Boolean | `error AND timeout` | Both terms |
| Grouping | `(error OR warn) AND wfe` | Grouped logic |
| Negation | `NOT debug` | Exclude term |
| Range | `status:[400 TO 499]` | Numeric range |

---

## 3. Time Range Filtering

### Format Options

| Format | Example | Cache-Friendly |
|---|---|---|
| `epoch_millis` | `1648500000000` | No — exact timestamps rarely repeat |
| `strict_date_optional_time` | `2026-03-29T00:00:00Z` | Yes, if rounded |
| Relative (`now`) | `now-5m` | Yes — ES rounds `now` to cache boundaries |

### Best Practice for kcugrep

- Use `epoch_millis` for precision (user-specified exact times).
- When the time range aligns to day/hour boundaries, round to those boundaries for better caching.
- For the `--follow` mode, `now` and `now-5s` are ideal (auto-rounded by ES).

```json
{
  "range": {
    "@timestamp": {
      "gte": "2026-03-29T00:00:00.000Z",
      "lt": "2026-03-30T00:00:00.000Z",
      "format": "strict_date_optional_time||epoch_millis"
    }
  }
}
```

---

## 4. Pagination Strategies

### 4a. Point-in-Time (PIT) + Search After (RECOMMENDED)

This is the **official ES recommendation** for paginating large result sets in user-facing applications.

From [official ES docs](https://www.elastic.co/docs/reference/elasticsearch/rest-apis/paginate-search-results#search-after):
> "We no longer recommend using the scroll API for deep pagination. If you need to preserve the index state while paging through more than 10,000 hits, use the search_after parameter with a point in time (PIT)."

PIT API was added in **ES 7.10.0** (confirmed from official API docs: `Generally available; Added in 7.10.0`).

**How it works:**
1. Open a PIT (creates a lightweight, consistent snapshot of the index)
2. Issue search requests with `search_after` using the PIT ID
3. Close the PIT when done

**Step 1: Open PIT**
```
POST /nlog-green-2026.03.29-*/_pit?keep_alive=5m
```
Response:
```json
{ "id": "46ToAw...base64..." }
```

**Step 2: First search (no search_after)**
```json
{
  "size": 10000,
  "query": { "..." },
  "pit": { "id": "<pit_id>", "keep_alive": "5m" },
  "sort": [
    { "@timestamp": "asc" },
    { "_shard_doc": "asc" }
  ]
}
```

> **Important:** When using PIT, do NOT specify an `index` in the search request — the PIT already encodes the target indices.  
> (Official docs: "A subsequent search request with the pit parameter must not specify index, routing, or preference values as these parameters are copied from the point in time.")

> **`_shard_doc`** is the recommended tiebreaker for PIT searches. It's guaranteed unique per document per shard, eliminating the risk of missing or duplicating documents.  
> (Official docs: "All PIT search requests add an implicit sort tiebreaker field called `_shard_doc`. The `_shard_doc` value is the combination of the shard index within the PIT and the Lucene's internal doc ID, it is unique per document and constant within a PIT.")

> **Performance note from official docs:** "Search after requests have optimizations that make them faster when the sort order is `_shard_doc` and total hits are not tracked. If you want to iterate over all documents regardless of the order, this is the most efficient option."

**Step 3: Subsequent searches (with search_after)**
```json
{
  "size": 10000,
  "query": { "..." },
  "pit": { "id": "<pit_id>", "keep_alive": "5m" },
  "sort": [
    { "@timestamp": "asc" },
    { "_shard_doc": "asc" }
  ],
  "search_after": [1648500000000, 12345]
}
```

The `search_after` values are the `sort` values from the last document of the previous page.

**Step 4: Close PIT**
```
DELETE /_pit
{ "id": "<pit_id>" }
```

**Why this is better than skygrep's current approach:**
- **Consistency:** PIT freezes the index state — new documents won't affect pagination results
- **Tiebreaker:** `_shard_doc` is guaranteed unique (skygrep uses `host` which can duplicate)
- **No global state mutation:** Each request is independent (skygrep mutates a global QUERY_BODY dict)
- **No sort value mismatch:** Tiebreaker sort field matches `search_after` values automatically

### 4b. Scroll API (DEPRECATED for user-facing search)

The Scroll API was designed for reindexing large datasets. ES documentation explicitly recommends against it for user-facing search:

> "We no longer recommend using the scroll API for deep pagination. If you need to preserve the index state while paging through more than 10,000 hits, use the search_after parameter with a point in time (PIT)."

Skygrep has the `--scroll-search` flag hidden — kcugrep should not implement scroll at all.

### 4c. Plain Search After (Without PIT)

Usable but **not recommended** for large result sets:
- Index state can change between pages (new documents appear, old ones get deleted)
- The tiebreaker must be a field guaranteed unique across documents

**kcugrep only implements PIT + Search After.**

---

## 5. Source Filtering

By default, ES returns the entire `_source` document. For log search, we only need specific fields.

```json
{
  "_source": ["@timestamp", "message", "service", "host", "severity", "region", "procid", "msgid", "structured_data", "ctx", "facility"],
  "query": { "..." }
}
```

Or using includes/excludes:
```json
{
  "_source": {
    "includes": ["@timestamp", "message", "service", "host", "severity", "region"],
    "excludes": []
  }
}
```

**Impact:** Reduces network bandwidth and JSON parsing time significantly for indices with many fields. Especially important when returning 10,000+ results.

---

## 6. Index Pattern Optimization

### Time-Series Index Naming

nlog uses the pattern: `nlog-{color}-{YYYY.MM.DD}-*`

**Optimization rules (carried from skygrep, keep these):**
1. If the search spans an entire month → use `nlog-green-YYYY.MM.*` (fewer indices to open)
2. If the search spans partial months → use per-day patterns `nlog-green-YYYY.MM.DD-*`
3. Combine patterns with commas: `nlog-green-2026.03.28-*,nlog-green-2026.03.29-*`

**New optimization for kcugrep:**
- When using PIT, open PIT against the computed index pattern. Subsequent searches don't need the index at all.
- For very wide ranges (30+ days), consider if the `nlog-errors` index is more appropriate (pre-filtered, less data).

### Index Sorting

If nlog indices are configured with `index.sort.field: @timestamp`, then range queries on `@timestamp` can skip entire segments. This is an ES-side optimization that benefits kcugrep automatically.

---

## 7. Cross-Cluster Search

ES supports cross-cluster search (CCS) using the `<cluster_name>:<index_pattern>` syntax.

```
# Search primary cluster only
nlog-green-2026.03.29-*

# Search specific remote cluster
lon1r1:nlog-green-2026.03.29-*

# Search all remote clusters
*:nlog-green-2026.03.29-*

# Search primary + all remote
nlog-green-2026.03.29-*,*:nlog-green-2026.03.29-*
```

**Skygrep's region handling (preserved in kcugrep):**
- `tuk1m1`, `tuk6m1`, `tuk5m1`, `tuk5r1` → primary cluster only (no prefix)
- Specific remote region → `<region>:nlog-...`
- No region specified → primary (`''`) + all remote (`*:`)

**CCS with PIT:** PIT supports cross-cluster search. Open the PIT against the cross-cluster index pattern and it handles the rest.

---

## 8. Async Search API

For long-running queries (5+ day ranges), the Async Search API is ideal.

From official ES API docs: `Generally available; Added in 7.7.0`.

> "Asynchronous search does not support scroll or search requests that include only the suggest section."

**Submit async search:**
```
POST /nlog-green-*/_async_search?wait_for_completion_timeout=5s
{
  "size": 10000,
  "query": { "..." },
  "sort": [{ "@timestamp": "asc" }]
}
```

If query completes within 5 seconds → returns results immediately (same as synchronous).
If query takes longer → returns a search ID for polling.

**Check status:**
```
GET /_async_search/status/<search_id>
```

**Get results:**
```
GET /_async_search/<search_id>
```

**Delete search:**
```
DELETE /_async_search/<search_id>
```

**kcugrep usage:** Use this for queries spanning more than 1 day. Show a progress spinner while waiting. If `wait_for_completion_timeout` returns quickly, the user sees no difference from a regular search.

---

## 9. Performance Best Practices

### Parallel Time-Sliced Queries

For 5+ day ranges (the main performance problem in skygrep):

1. Split the time range into per-day (or per-hour for very large data) slices
2. Execute each slice as a separate goroutine
3. Merge results in timestamp order
4. Stream output as each slice completes (for incremental display)

```
Day 1: goroutine 1 → search(day1_start, day1_end) → results chan
Day 2: goroutine 2 → search(day2_start, day2_end) → results chan
Day 3: goroutine 3 → search(day3_start, day3_end) → results chan
...
Merger: reads from all channels, outputs in @timestamp order
```

### Request Cache

- Filters in `filter` context are cached.
- Aggregation results on read-only indices are cached.
- Use `"request_cache": true` explicitly if needed.

### Shard Routing

If indices use custom routing (e.g., by region), queries can be routed to specific shards:
```json
{ "query": { "..." }, "routing": "tuk1m1" }
```
This avoids fan-out to all shards. Requires routing to be configured at index creation time.

### Terminate After

For `--count` mode, `terminate_after` can short-circuit counting without scanning all matching docs:
```json
{ "terminate_after": 100000, "query": { "..." } }
```
Useful if user just wants to know "are there results?" rather than exact count.

---

## 10. Error Handling

### Common ES Errors and User-Friendly Messages

| Status Code | ES Error | kcugrep Message |
|---|---|---|
| 400 | `search_phase_execution_exception` | "Query syntax error. Check for leading wildcards (*foo) or unbalanced quotes." |
| 401 | `security_exception` | "Authentication required. Use -u/--user or set KCUGREP_USER env var." |
| 403 | `security_exception` | "Access denied. Check your permissions for this index." |
| 404 | `index_not_found_exception` | "No indices match the time range. Try a broader range with -s." |
| 408 | timeout | "Search timed out. Try narrowing the time range or adding more filters." |
| 429 | `circuit_breaking_exception` | "Cluster is overloaded. Retry in a moment." |
| 503 | unavailable | "Elasticsearch cluster unavailable. Check VPN connection." |
| Connection refused | — | "Cannot connect to <url>. Are you on VPN?" |

### Retry Strategy

For transient errors (429, 503, connection timeouts):
- Retry up to 3 times
- Exponential backoff: 1s → 2s → 4s
- Log retries to stderr

---

## Quick Reference: kcugrep Query Flow

```
1. Parse CLI flags
2. Build index pattern from time range + region
3. Build bool query:
   - must: query_string (user expression)
   - filter: time range, service, host, severity, region (as term filters)
4. Open PIT against index pattern
5. Execute search with PIT + sort [@timestamp asc, _shard_doc asc]
6. For each page: output formatted results, then search_after with last doc's sort values
7. Close PIT
8. If --follow: loop steps 4-7 every 5 seconds with sliding time window
```
