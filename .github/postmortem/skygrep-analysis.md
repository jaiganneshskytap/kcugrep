# Post-Mortem: skygrep v0.71

> **Date:** 2026-03-29  
> **Analyzed by:** kcugrep development team  
> **Source:** `/skygrep_old_code/skygrep` (547 lines, Python 3)  
> **Purpose:** Identify bugs, flaws, strengths, and improvement opportunities to inform the kcugrep rewrite

---

## Executive Summary

skygrep is a functional but aging Python CLI tool for querying nlog Elasticsearch clusters. It has **10 bugs** (2 crash-level, 4 logic errors, 4 minor), **6 performance issues**, **2 security concerns**, and **7 deprecated dependencies/APIs**. The core design is sound — the query builder, index pattern optimizer, and follow mode are well-conceived. The rewrite should preserve these patterns while fixing all identified issues.

---

## 1. BUGS

### BUG-01: `raw_input()` Causes NameError on Python 3 (CRASH)

**Location:** Lines 222, 243  
**Severity:** Critical — crashes the auth flow  
**Description:** `raw_input()` is a Python 2 function that doesn't exist in Python 3. When the interactive authentication prompt triggers (401 from ES), this crashes with `NameError: name 'raw_input' is not defined`.  
**Impact:** Any user who needs LDAP authentication will experience a crash instead of a login prompt.  
**Fix in kcugrep:** Use Go's `bufio.NewReader` + `term.ReadPassword()` for interactive input.

### BUG-02: `__del__` AttributeError on Connection Failure (CRASH)

**Location:** Lines 197-207 (init order), Line 202 (destructor)  
**Severity:** Critical — produces ugly traceback on a common error  
**Description:** `self.es = self.get_es_connection(url)` was called before `self.original_result_size` and `self.total_returned_results` were initialized. When connection fails, `exit_error()` triggers `sys.exit(1)`, Python garbage-collects the `SkyGrep` object, and `__del__` crashes because those attributes don't exist.  
**Status:** **Fixed** (2026-03-29) — moved `self.es` assignment after all attribute initializations.  
**Fix in kcugrep:** Go doesn't have `__del__` — use explicit cleanup with `defer`. No destructor-based warnings.

### BUG-03: search_after Tiebreaker Mismatch (Logic Error)

**Location:** Line 265 (sort definition) vs Line 358 (search_after cursor)  
**Severity:** High — can skip or duplicate logs during pagination  
**Description:**
- When `search_after` is in the query, sort is set to: `[{"@timestamp": "asc"}, {"service": "asc"}]`
- But the `search_after` cursor is built from: `[sort[0], _source['host']]`
- The sort uses `service` as tiebreaker, but the cursor uses `host` value
- ES expects the `search_after` values to match the sort fields exactly  
**Impact:** When two logs have the same timestamp, the wrong tiebreaker value can cause logs to be skipped or duplicated at page boundaries.  
**Fix in kcugrep:** Use PIT + `_shard_doc` as tiebreaker. `_shard_doc` is guaranteed unique per document.

### BUG-04: Mutable Global QUERY_BODY (Logic Error)

**Location:** Lines 42-63 (global dict), Line 252 (mutation), Line 265 (search_after key added)  
**Severity:** Medium — affects follow mode and repeated searches  
**Description:** `QUERY_BODY` is a module-level dict that gets mutated in-place:
- `query_body()` modifies `QUERY_BODY['query']['bool']['filter']` and `QUERY_BODY['query']['bool']['must']`
- `search()` adds `QUERY_BODY['search_after']` and `QUERY_BODY['sort']` keys
- These keys are **never removed**, so subsequent calls (in follow mode) inherit stale `search_after` cursors  
**Impact:** Follow mode may skip logs or produce unexpected pagination behavior after the first iteration.  
**Fix in kcugrep:** Build a new query dict for every search request. No shared mutable state.

### BUG-05: SIGPIPE Handling Fails on Windows

**Location:** Line 389  
**Severity:** Low — skygrep was likely never used on Windows  
**Description:** `signal(SIGPIPE, SIG_DFL)` references `SIGPIPE` which doesn't exist on Windows. This would crash on import.  
**Fix in kcugrep:** Go handles broken pipes gracefully by default. Use `signal.Reset(syscall.SIGPIPE)` only on Unix builds with build tags.

### BUG-06: Follow Mode Doesn't Reset search_after State

**Location:** Lines 371-381  
**Severity:** Medium — follow mode may break after first pagination  
**Description:** After `self.search()` completes in the follow loop, `self.result_size` is reset to 10000, but if `search_after` was added to the global `QUERY_BODY` (BUG-04), the next iteration starts with a stale cursor instead of fresh.  
**Fix in kcugrep:** Each follow iteration creates a fresh query. No carryover state.

### BUG-07: Non-UTC Timezone Edge Cases in Date Parsing

**Location:** Lines 519-530  
**Severity:** Low  
**Description:** `dateparser.parse()` is called with `TIMEZONE: 'UTC'` and `RETURN_AS_TIMEZONE_AWARE: True`. However, inputs like "3pm" or "March 15" without timezone are ambiguous. If users are in non-UTC timezones, their intuitive sense of "3 hours ago" is correct (relative), but "March 15 3pm" would be interpreted as UTC, not local time.  
**Fix in kcugrep:** Document that all times are UTC. Optionally support `--timezone` flag.

### BUG-08: Empty Expression Defaults to `*` Glob Silently

**Location:** Lines 117-122  
**Severity:** Low — by design, but surprising  
**Description:** When no expression is provided, it defaults to `*` which matches all logs. Combined with the 30-second default time range, this returns all recent logs. Not a bug per se, but undocumented behavior that could surprise users or cause large result sets.  
**Fix in kcugrep:** Keep behavior but log a hint: "No expression provided, searching for all logs in time range."

### BUG-09: Recursive search() Can Stack Overflow on Very Large Result Sets

**Location:** Lines 355-363  
**Severity:** Low — would require millions of results  
**Description:** The `search_after` pagination is implemented via recursion. For extremely large result sets, this could hit Python's recursion limit (default 1000 → supports up to ~10 million results at 10k per call, so unlikely in practice).  
**Fix in kcugrep:** Use iterative loop (already planned in pagination design).

### BUG-10: `--output-template` Can Crash on Unknown Fields

**Location:** Lines 311-322  
**Severity:** Low  
**Description:** If a user provides `--output-template '$nonexistent_field'`, `Template.substitute()` raises `KeyError`. The fallback catches this for the default template but not for custom templates.  
**Fix in kcugrep:** Use `Template.safe_substitute()` equivalent — Go's template engine handles missing fields gracefully with `{{.Field}}` syntax.

---

## 2. PERFORMANCE ISSUES

### PERF-01: No Parallel Queries for Large Time Ranges

**Impact:** A 5-day search runs sequentially against one massive index pattern. ES must fan out to many shards across days.  
**Improvement:** Split into per-day (or per-hour) queries in parallel goroutines. Merge results in timestamp order. Expected 3-5x speedup for multi-day ranges.

### PERF-02: Full `_source` Retrieval

**Impact:** Every hit returns ALL fields in the document, even if the output template only uses 8-10 fields.  
**Improvement:** Add `_source` filtering to only retrieve needed fields. Reduces network bandwidth and JSON parsing by ~50-70% for documents with many fields.

### PERF-03: No Point-in-Time (PIT) API Usage

**Impact:** Without PIT, the index state can change between search_after pages. Docs can appear or disappear mid-pagination.  
**Improvement:** Use PIT + search_after with `_shard_doc` tiebreaker for consistent, reliable pagination.

### PERF-04: query_string Embeds Structured Filters

**Impact:** `service:wfe AND severity:err` inside `query_string` requires parsing and scoring. This is slower than using `term` filters in `filter` context which are cached and don't score.  
**Improvement:** Extract service, host, severity, region to separate `term` filters in the `bool.filter` array. Only the user's search expression stays in `query_string`.

### PERF-05: Exact Epoch Millis Timestamps Defeat Request Cache

**Impact:** `"gte": 1648500000123, "lte": 1648500030456` — the exact milliseconds mean the filter is unique every query, defeating ES's shard request cache.  
**Improvement:** Round timestamps to the nearest second or minute boundary when possible. For follow mode, use ES's `now-5s` relative syntax which is cache-friendly.

### PERF-06: No Async Search for Long-Running Queries

**Impact:** When a 5+ day query takes minutes, the user sees no feedback and the connection may time out.  
**Improvement:** Use ES Async Search API — submit the query, poll for results, show progress. If it completes quickly (< 5s), return immediately (same UX as sync search).

---

## 3. SECURITY ISSUES

### SEC-01: TLS Certificate Verification Disabled

**Location:** Line 209 — `verify_certs=False`  
**Impact:** All HTTPS connections are vulnerable to man-in-the-middle attacks. Credentials (LDAP username/password) sent over unverified TLS can be intercepted.  
**Fix in kcugrep:** TLS verification ON by default. Add `--tls-skip-verify` flag for development/testing with a warning message.

### SEC-02: Password Visible in Process List

**Location:** `-p`/`--password` flag on command line  
**Impact:** `skygrep -u user -p mypassword ...` — the password is visible in `ps aux` output.  
**Fix in kcugrep:** Accept password via:
1. Interactive prompt (preferred)
2. Environment variable `KCUGREP_PASSWORD`
3. `-p` flag (with a deprecation warning)

---

## 4. DEPRECATED APIs & DEPENDENCIES

| Item | Issue | Replacement in kcugrep |
|---|---|---|
| `pkg_resources` | Deprecated in Python 3.9+ in favor of `importlib.metadata` | Go: build-time version injection via `ldflags` |
| `elasticsearch==7.10.1` | ES 7.x client is in maintenance mode | `go-elasticsearch/v8` |
| `body` param in `es.search()` | Deprecated in elasticsearch-py 8.x | Go client uses functional options |
| `http_auth` param | Deprecated in elasticsearch-py 8.x, replaced by `basic_auth` | Go client uses `Username`/`Password` config fields |
| `urllib3==1.23` | Released 2018, current is 2.x | Go's `net/http` — no dependency needed |
| `chardet<3.0.3` | Extremely outdated pin | Go handles encoding natively |
| Scroll API (`--scroll-search`) | Deprecated for user-facing search in ES 7.10+ | PIT + search_after |

---

## 5. WHAT'S GOOD (Preserve in kcugrep)

### GOOD-01: Smart Index Pattern Generation

The `get_index_suffixes()` function (lines 154-166) intelligently rolls up full months into `YYYY.MM.*` patterns instead of listing 28-31 individual day patterns. This reduces the number of indices ES needs to open and is a meaningful optimization. **Port this logic directly.**

### GOOD-02: Lucene Query Builder with Proper Escaping

`SkytapServiceQuery.lucene_string` (lines 124-152) correctly escapes special Elasticsearch characters and handles context strings specially (replacing `/` with spaces for tokenized indices). **Port the escaping logic, but move structured fields to `term` filters.**

### GOOD-03: Follow Mode

The `follow()` method (lines 371-381) implements a clean poll-every-5-seconds pattern with progressive time windows. **Port this with improvements:** use goroutines + context cancellation, proper cleanup of PIT on exit.

### GOOD-04: Context String Slash Handling

Lines 148-151: For environments where `ctx` is tokenized on `/`, the code strips slashes and applies custom escaping (without escaping `/`). This domain-specific logic is important. **Preserve it.**

### GOOD-05: Output Template System

The `$timestamp $region:$host $service ...` template system using Python's `string.Template` is clean and user-extensible via `--output-template`. **Port to Go templates with `{{.Timestamp}}` syntax.** Support both new and legacy (`$field`) syntax for backward compatibility.

### GOOD-06: Mutually Exclusive Flag Validation

Lines 500-510: The manual checks for conflicting flags (--url vs --environment, --day vs --start-time, etc.) are correct and provide clear error messages. **Use cobra's `MarkFlagsMutuallyExclusive()` for declarative validation.**

### GOOD-07: Severity-Based Search

The `--severity` flag with defined valid values (alert, crit, err, warn, notice, info, debug) is essential for log analysis. **Keep the same values and add color coding per severity.**

---

## 6. IMPROVEMENT MATRIX

| Area | skygrep (Current) | kcugrep (Target) |
|---|---|---|
| **Language** | Python 3 (interpreted) | Go (compiled, single binary) |
| **Distribution** | `pip install` (requires Python) | Single binary, no dependencies |
| **Startup time** | ~300ms | ~10ms |
| **ES Client** | `elasticsearch-py` 7.10.1 | `go-elasticsearch` v8 |
| **Pagination** | search_after (buggy tiebreaker) | PIT + search_after + `_shard_doc` |
| **Large time ranges** | Sequential, slow (5+ min for 5 days) | Parallel time-sliced goroutines |
| **Field filtering** | Full `_source` (all fields) | `_source` includes only needed fields |
| **Query filters** | All in `query_string` (uncached) | `term` filters in `filter` context (cached) |
| **TLS** | Verification disabled | Verification ON, opt-out flag |
| **Auth** | `raw_input()` crashes on Python 3 | `bufio.Reader` + `term.ReadPassword()` |
| **Error messages** | Raw tracebacks on failures | Context-aware, actionable messages |
| **Output** | Plain text, no color | Color-coded by severity |
| **Exit codes** | 0 or 1 | grep-compatible (0=found, 1=not found, 2+=errors) |
| **Signal handling** | Unix only (SIGPIPE) | Cross-platform via context cancellation |
| **Long query UX** | No feedback | Async search with progress indication |
| **State** | Mutable global dict | Immutable query per request |

---

## 7. FLAG MIGRATION TABLE

| Short | Long (skygrep) | Long (kcugrep) | Change | Notes |
|---|---|---|---|---|
| `-E` | `--environment` | `--environment` | Same | |
| `-U` | `--url` | `--url` | Same | |
| `-u` | `--user` | `--user` | Same | |
| `-p` | `--password` | `--password` | Same | Add env var support |
| `-N` | `--no-separator` | `--no-separator` | Same | |
| `-c` | `--count` | `--count` | Same | |
| `-v` | `--version` | `--version` | Same | Built-in cobra |
| `-t` | `--output-template` | `--output-template` | Same | Support both `$field` and `{{.Field}}` |
| `-s` | `--start-time` | `--start-time` | Same | |
| `-e` | `--end-time` | `--end-time` | Same | |
| `-d` | `--day` | `--day` | Same | |
| `-f` | `--follow` | `--follow` | Same | |
| `-Y` | `--service` / `--svc` | `--service` / `--svc` | Same | |
| `-H` | `--host` | `--host` | Same | |
| `-C` | `--context-string` / `--ctx` | `--context-string` / `--ctx` | Same | |
| `-S` | `--severity` / `--sev` | `--severity` / `--sev` | Same | |
| `-R` | `--region` | `--region` | Same | |
| `-A` | `--advanced` | `--advanced` | Same | |
| | `--default-or` | `--default-or` | Same | |
| | `--errors-index` | `--errors-index` | Same | |
| | `--index-pattern` | `--index-pattern` | Same | |
| `-V` | `--verbatim-output` | `--json` | **Renamed** | Clearer name |
| | `--result-size` | `--result-size` | Same | |
| | `--scroll-search` | *(removed)* | **Removed** | Deprecated, replaced by PIT |
| *(new)* | — | `--tls-skip-verify` | **Added** | Opt-in TLS skip |
| *(new)* | — | `--debug` | **Added** | ES request logging |
| *(new)* | — | `--parallel` | **Added** | Force parallel time-slicing |
| *(new)* | — | `--timeout` | **Added** | Custom search timeout |
