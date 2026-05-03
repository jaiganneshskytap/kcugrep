---
applyTo: "internal/client/**,internal/search/**"
---

# Elasticsearch Go Client — `internal/client/` and `internal/search/`

> Full reference: [.github/skills/go-elasticsearch-client.md](../skills/go-elasticsearch-client.md)

## Package
`github.com/elastic/go-elasticsearch/v8` v8.19.3 — do NOT use v9.

## Client Construction Rules
- Always pass a custom `http.Transport` with explicit timeouts (`ResponseHeaderTimeout: 10 * time.Minute` for large searches)
- `InsecureSkipVerify` must default to `false` — only set when `--tls-skip-verify` flag is explicitly passed
- Set `RetryOnStatus: []int{429, 502, 503, 504}` and `MaxRetries: 3` with exponential backoff
- Add `User-Agent: kcugrep/1.0` header

```go
cfg := elasticsearch.Config{
    Addresses:     []string{address},
    Username:      user,
    Password:      password,
    Transport:     transport,            // custom http.Transport required
    RetryOnStatus: []int{429, 502, 503, 504},
    MaxRetries:    3,
    RetryBackoff:  func(attempt int) time.Duration {
        return time.Duration(1<<uint(attempt)) * time.Second
    },
}
```

## Pagination — PIT + search_after ONLY
NEVER use the scroll API. It is deprecated in ES 8.x. Always use PIT + `search_after`:

```go
// 1. Open PIT
pitResp, err := es.OpenPointInTime(indices, es.OpenPointInTime.WithKeepAlive("2m"))

// 2. First search — no search_after
// 3. Each subsequent page — use last hit's sort values as search_after
// 4. Always close PIT when done (even on error — use defer)
defer es.ClosePointInTime(...)
```

## Tiebreaker — ALWAYS `_shard_doc`
Sort must be `[{"@timestamp": "asc"}, {"_shard_doc": "asc"}]`.
The `_shard_doc` tiebreaker is guaranteed unique per document.
NEVER use `service` or `host` as the tiebreaker — that was BUG-03 in skygrep and caused log skipping/duplication.

## Query State — Build Fresh Every Request
NEVER mutate a shared query variable. Build a new query struct for every `Search()` call.
Shared mutable query state caused BUG-04 in skygrep (stale `search_after` cursor in follow mode).

## Response Parsing
```go
var result map[string]interface{}
if err := json.NewDecoder(res.Body).Decode(&result); err != nil { ... }
defer res.Body.Close()

// Check ES-level errors (not just HTTP errors)
if res.IsError() {
    return fmt.Errorf("ES error [%s]: %s", res.Status(), result["error"])
}
```

## Auth Prompt (Interactive)
When ES returns 401, prompt with `golang.org/x/term.ReadPassword()`. Never use `fmt.Scan` — it echoes the password.
