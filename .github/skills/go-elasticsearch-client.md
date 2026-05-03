# Skill: Go Elasticsearch 8.x Client (`go-elasticsearch`)

> **Package:** `github.com/elastic/go-elasticsearch/v8` (latest: v8.19.3, published Feb 11, 2026)  
> **Verified against:** https://pkg.go.dev/github.com/elastic/go-elasticsearch/v8 (2026-03-29)  
> **Verified against:** https://github.com/elastic/go-elasticsearch (6k stars, 73 contributors, Apache-2.0)  
> **Verified against:** https://www.elastic.co/docs/reference/elasticsearch/clients/go (official Elastic docs)  
> **Applies to:** kcugrep — ES 8.x Go client usage patterns  
> **Last Updated:** 2026-03-29

### Official Source Verification

From the official go-elasticsearch README and Elastic docs:
- **Official Elastic client:** Yes — maintained at `elastic/go-elasticsearch`
- **Two API styles:** Low-level (functional options) and Fully Typed API (added v8.4.0)
- **Features confirmed:** One-to-one mapping with REST API, automatic retries, request compression, node discovery, OpenTelemetry instrumentation, interceptors for custom middleware, fluent DSL builders (esdsl)
- **Forward compatible:** Clients support communicating with greater or equal minor versions of ES
- **Go version policy:** Since v8.12.0, follows Go's release policy (each major Go release supported until two newer releases exist)
- **Note:** v9.x is now available (`v9.3.1`), but we use v8 to match our ES 8.x clusters
- **Config fields confirmed from pkg.go.dev:** `Addresses`, `Username`, `Password`, `APIKey`, `ServiceToken`, `CloudID`, `CACert`, `CertificateFingerprint`, `Header`, `RetryOnStatus` (default: 502,503,504), `MaxRetries` (default: 3), `RetryBackoff`, `DisableRetry`, `CompressRequestBody`, `Transport`, `Logger`

---

## Table of Contents

1. [Client Setup & Configuration](#1-client-setup--configuration)
2. [Authentication Methods](#2-authentication-methods)
3. [TLS Configuration](#3-tls-configuration)
4. [Connection Health & Info](#4-connection-health--info)
5. [Executing Searches](#5-executing-searches)
6. [Point-in-Time (PIT) Operations](#6-point-in-time-pit-operations)
7. [Search After Pagination](#7-search-after-pagination)
8. [Count API](#8-count-api)
9. [Async Search API](#9-async-search-api)
10. [Response Parsing](#10-response-parsing)
11. [Retry & Resilience](#11-retry--resilience)
12. [Connection Pooling](#12-connection-pooling)
13. [Logging & Debugging](#13-logging--debugging)

---

## 1. Client Setup & Configuration

### Basic Client (from official docs)

From pkg.go.dev documentation:
> "The ELASTICSEARCH_URL environment variable is used instead of the default URL, when set. Use a comma to separate multiple URLs."

```go
import (
    "github.com/elastic/go-elasticsearch/v8"
)

func newClient(address string) (*elasticsearch.Client, error) {
    cfg := elasticsearch.Config{
        Addresses: []string{address},
    }
    return elasticsearch.NewClient(cfg)
}
```

### Full Configuration (Recommended for kcugrep)

```go
import (
    "net"
    "net/http"
    "time"
    "github.com/elastic/go-elasticsearch/v8"
)

func newClient(address, user, password string, skipTLS bool) (*elasticsearch.Client, error) {
    transport := &http.Transport{
        MaxIdleConnsPerHost:   10,
        ResponseHeaderTimeout: 10 * time.Minute, // Long timeout for large searches
        DialContext: (&net.Dialer{
            Timeout:   30 * time.Second,
            KeepAlive: 30 * time.Second,
        }).DialContext,
        TLSClientConfig: &tls.Config{
            InsecureSkipVerify: skipTLS, // Only when --tls-skip-verify is set
        },
    }

    cfg := elasticsearch.Config{
        Addresses: []string{address},
        Username:  user,
        Password:  password,
        Transport: transport,
        Header: http.Header{
            "User-Agent": []string{"kcugrep/1.0"},
        },
        // Retry on 429 (Too Many Requests) and 502/503/504
        RetryOnStatus: []int{429, 502, 503, 504},
        MaxRetries:    3,
        RetryBackoff:  func(attempt int) time.Duration {
            return time.Duration(1<<uint(attempt)) * time.Second // 1s, 2s, 4s
        },
    }

    return elasticsearch.NewClient(cfg)
}
```

### Key Configuration Fields

| Field | Purpose | kcugrep Value |
|---|---|---|
| `Addresses` | ES endpoint URLs | From `-E`/`-U` flags |
| `Username`, `Password` | Basic auth credentials | From `-u`/`-p` flags |
| `RetryOnStatus` | HTTP codes to retry | `[429, 502, 503, 504]` |
| `MaxRetries` | Max retry attempts | `3` |
| `RetryBackoff` | Backoff function | Exponential: 1s, 2s, 4s |
| `Transport` | Custom HTTP transport | TLS config, timeouts |
| `Header` | Custom HTTP headers | User-Agent header |

---

## 2. Authentication Methods

### Basic Auth (Username/Password — Primary for kcugrep)

```go
cfg := elasticsearch.Config{
    Addresses: []string{"https://kibana.prod.skytap.com/elasticsearch"},
    Username:  "myuser",
    Password:  "mypassword",
}
```

### API Key Auth

```go
cfg := elasticsearch.Config{
    Addresses: []string{"https://..."},
    APIKey:    "base64-encoded-api-key",
}
```

### Interactive Auth Flow for kcugrep

```go
import (
    "bufio"
    "fmt"
    "os"
    "golang.org/x/term"
)

func promptCredentials() (string, string, error) {
    reader := bufio.NewReader(os.Stdin)

    fmt.Fprint(os.Stderr, "Username: ")
    username, err := reader.ReadString('\n')
    if err != nil {
        return "", "", err
    }
    username = strings.TrimSpace(username)

    fmt.Fprint(os.Stderr, "Password: ")
    passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
    fmt.Fprintln(os.Stderr) // newline after password
    if err != nil {
        return "", "", err
    }

    return username, string(passwordBytes), nil
}
```

### Auth Detection Flow

```go
func getClient(address, user, password string, skipTLS bool) (*elasticsearch.Client, error) {
    // Try without auth first
    client, err := newClient(address, "", "", skipTLS)
    if err != nil {
        return nil, fmt.Errorf("creating client: %w", err)
    }

    res, err := client.Info()
    if err != nil {
        return nil, fmt.Errorf("connecting to %s: %w", address, err)
    }
    defer res.Body.Close()

    if res.StatusCode == 401 {
        // Auth required
        if user == "" || password == "" {
            fmt.Fprintln(os.Stderr, "Authentication required. Please provide credentials.")
            user, password, err = promptCredentials()
            if err != nil {
                return nil, fmt.Errorf("reading credentials: %w", err)
            }
        }
        return newClient(address, user, password, skipTLS)
    }

    if res.IsError() {
        return nil, fmt.Errorf("elasticsearch returned %s", res.Status())
    }

    return client, nil
}
```

---

## 3. TLS Configuration

### With Certificate Verification (Production)

```go
import "crypto/tls"

transport := &http.Transport{
    TLSClientConfig: &tls.Config{
        MinVersion: tls.VersionTLS12,
    },
}
```

### Skip Verification (Development — opt-in only)

```go
transport := &http.Transport{
    TLSClientConfig: &tls.Config{
        InsecureSkipVerify: true, // ONLY when --tls-skip-verify flag is set
    },
}
```

**kcugrep behavior:**
- Default: TLS verification ON (unlike skygrep which had `verify_certs=False`)
- `--tls-skip-verify` flag: Explicitly opt-in to skip verification
- Print a warning to stderr when TLS verification is skipped

---

## 4. Connection Health & Info

### Test Connection & Get ES Version

```go
func getClusterInfo(client *elasticsearch.Client) (string, error) {
    res, err := client.Info()
    if err != nil {
        return "", fmt.Errorf("getting cluster info: %w", err)
    }
    defer res.Body.Close()

    if res.IsError() {
        return "", fmt.Errorf("cluster info returned %s", res.Status())
    }

    var info struct {
        Version struct {
            Number string `json:"number"`
        } `json:"version"`
        ClusterName string `json:"cluster_name"`
    }

    if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
        return "", fmt.Errorf("parsing cluster info: %w", err)
    }

    return info.Version.Number, nil
}
```

This replaces skygrep's `es.info()` call and lets us auto-detect the ES version.

---

## 5. Executing Searches

### Using the Typed API (ES 8.x Go Client)

The go-elasticsearch v8 client provides both a low-level API and a typed API. For kcugrep, we use the **low-level API with JSON** for maximum control:

```go
import (
    "bytes"
    "context"
    "encoding/json"
    "strings"
)

func executeSearch(ctx context.Context, client *elasticsearch.Client, index string, queryBody map[string]interface{}) (*SearchResponse, error) {
    var buf bytes.Buffer
    if err := json.NewEncoder(&buf).Encode(queryBody); err != nil {
        return nil, fmt.Errorf("encoding query: %w", err)
    }

    res, err := client.Search(
        client.Search.WithContext(ctx),
        client.Search.WithIndex(index),
        client.Search.WithBody(&buf),
        client.Search.WithTimeout("600s"),
    )
    if err != nil {
        return nil, fmt.Errorf("executing search: %w", err)
    }
    defer res.Body.Close()

    if res.IsError() {
        return nil, parseESError(res)
    }

    var result SearchResponse
    if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
        return nil, fmt.Errorf("parsing search response: %w", err)
    }

    return &result, nil
}
```

### Response Structs

```go
type SearchResponse struct {
    Hits struct {
        Total struct {
            Value    int    `json:"value"`
            Relation string `json:"relation"`
        } `json:"total"`
        Hits []Hit `json:"hits"`
    } `json:"hits"`
    Shards struct {
        Total      int `json:"total"`
        Successful int `json:"successful"`
        Failed     int `json:"failed"`
    } `json:"_shards"`
    PitID string `json:"pit_id,omitempty"`
}

type Hit struct {
    Source json.RawMessage `json:"_source"`
    Sort   []interface{}   `json:"sort"`
}

type LogEntry struct {
    Timestamp      string `json:"@timestamp"`
    Message        string `json:"message"`
    Service        string `json:"service"`
    Host           string `json:"host"`
    Severity       string `json:"severity"`
    Region         string `json:"region"`
    ProcID         string `json:"procid"`
    MsgID          string `json:"msgid"`
    StructuredData string `json:"structured_data"`
    Ctx            string `json:"ctx"`
    Facility       string `json:"facility"`
}
```

---

## 6. Point-in-Time (PIT) Operations

### Open PIT

```go
func openPIT(ctx context.Context, client *elasticsearch.Client, index string, keepAlive string) (string, error) {
    res, err := client.OpenPointInTime(
        []string{index},
        keepAlive,
        client.OpenPointInTime.WithContext(ctx),
    )
    if err != nil {
        return "", fmt.Errorf("opening PIT: %w", err)
    }
    defer res.Body.Close()

    if res.IsError() {
        return "", fmt.Errorf("PIT open returned %s", res.Status())
    }

    var pit struct {
        ID string `json:"id"`
    }
    if err := json.NewDecoder(res.Body).Decode(&pit); err != nil {
        return "", fmt.Errorf("parsing PIT response: %w", err)
    }

    return pit.ID, nil
}
```

### Close PIT

```go
func closePIT(ctx context.Context, client *elasticsearch.Client, pitID string) error {
    body := fmt.Sprintf(`{"id": "%s"}`, pitID)
    res, err := client.ClosePointInTime(
        client.ClosePointInTime.WithContext(ctx),
        client.ClosePointInTime.WithBody(strings.NewReader(body)),
    )
    if err != nil {
        return fmt.Errorf("closing PIT: %w", err)
    }
    defer res.Body.Close()
    return nil
}
```

### Search with PIT (No Index in Search Request)

```go
func searchWithPIT(ctx context.Context, client *elasticsearch.Client, pitID string, queryBody map[string]interface{}, searchAfter []interface{}) (*SearchResponse, error) {
    // Add PIT to query
    queryBody["pit"] = map[string]interface{}{
        "id":         pitID,
        "keep_alive": "5m",
    }

    // Add sort with _shard_doc tiebreaker
    queryBody["sort"] = []interface{}{
        map[string]interface{}{"@timestamp": "asc"},
        map[string]interface{}{"_shard_doc": "asc"},
    }

    // Add search_after if we have a cursor
    if searchAfter != nil {
        queryBody["search_after"] = searchAfter
    }

    var buf bytes.Buffer
    if err := json.NewEncoder(&buf).Encode(queryBody); err != nil {
        return nil, fmt.Errorf("encoding query: %w", err)
    }

    // NOTE: No index specified — PIT already encodes the target indices
    res, err := client.Search(
        client.Search.WithContext(ctx),
        client.Search.WithBody(&buf),
    )
    if err != nil {
        return nil, fmt.Errorf("executing PIT search: %w", err)
    }
    defer res.Body.Close()

    if res.IsError() {
        return nil, parseESError(res)
    }

    var result SearchResponse
    if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
        return nil, fmt.Errorf("parsing search response: %w", err)
    }

    return &result, nil
}
```

---

## 7. Search After Pagination

### Full Pagination Loop

```go
func paginateSearch(ctx context.Context, client *elasticsearch.Client, index string, query map[string]interface{}, maxResults int, outputFn func(Hit) error) error {
    // Open PIT
    pitID, err := openPIT(ctx, client, index, "5m")
    if err != nil {
        return err
    }
    defer closePIT(context.Background(), client, pitID) // Always close, even on error

    pageSize := 10000
    if maxResults < pageSize {
        pageSize = maxResults
    }
    query["size"] = pageSize

    var searchAfter []interface{}
    totalReturned := 0

    for totalReturned < maxResults {
        // Check for cancellation
        select {
        case <-ctx.Done():
            return ctx.Err()
        default:
        }

        result, err := searchWithPIT(ctx, client, pitID, query, searchAfter)
        if err != nil {
            return err
        }

        hits := result.Hits.Hits
        if len(hits) == 0 {
            break // No more results
        }

        // Process hits
        for _, hit := range hits {
            if totalReturned >= maxResults {
                break
            }
            if err := outputFn(hit); err != nil {
                return err
            }
            totalReturned++
        }

        // Set search_after cursor from last hit
        lastHit := hits[len(hits)-1]
        searchAfter = lastHit.Sort

        // Update PIT ID (may change between requests)
        if result.PitID != "" {
            pitID = result.PitID
        }

        // If we got fewer results than page size, we've exhausted the results
        if len(hits) < pageSize {
            break
        }
    }

    return nil
}
```

**Key differences from skygrep:**
- Uses PIT for consistent snapshot
- Uses `_shard_doc` as tiebreaker (not `host`)
- No mutable global state
- Context-aware (cancellation support)
- Streams results through `outputFn` callback (no buffering all results in memory)

---

## 8. Count API

```go
func countDocuments(ctx context.Context, client *elasticsearch.Client, index string, queryBody map[string]interface{}) (int, error) {
    // Count only needs the query, not sort/size/pit
    countBody := map[string]interface{}{
        "query": queryBody["query"],
    }

    var buf bytes.Buffer
    if err := json.NewEncoder(&buf).Encode(countBody); err != nil {
        return 0, fmt.Errorf("encoding count query: %w", err)
    }

    res, err := client.Count(
        client.Count.WithContext(ctx),
        client.Count.WithIndex(index),
        client.Count.WithBody(&buf),
    )
    if err != nil {
        return 0, fmt.Errorf("executing count: %w", err)
    }
    defer res.Body.Close()

    if res.IsError() {
        return 0, parseESError(res)
    }

    var result struct {
        Count int `json:"count"`
    }
    if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
        return 0, fmt.Errorf("parsing count response: %w", err)
    }

    return result.Count, nil
}
```

---

## 9. Async Search API

For long-running queries (5+ day ranges):

```go
func asyncSearch(ctx context.Context, client *elasticsearch.Client, index string, queryBody map[string]interface{}) (*SearchResponse, error) {
    var buf bytes.Buffer
    if err := json.NewEncoder(&buf).Encode(queryBody); err != nil {
        return nil, err
    }

    // Submit async search — wait up to 5s for completion
    res, err := client.AsyncSearch.Submit(
        client.AsyncSearch.Submit.WithContext(ctx),
        client.AsyncSearch.Submit.WithIndex(index),
        client.AsyncSearch.Submit.WithBody(&buf),
        client.AsyncSearch.Submit.WithWaitForCompletionTimeout("5s"),
        client.AsyncSearch.Submit.WithKeepOnCompletion(true),
    )
    if err != nil {
        return nil, fmt.Errorf("submitting async search: %w", err)
    }
    defer res.Body.Close()

    var asyncResult struct {
        ID               string         `json:"id"`
        IsRunning        bool           `json:"is_running"`
        IsPartial        bool           `json:"is_partial"`
        Response         SearchResponse `json:"response"`
    }
    if err := json.NewDecoder(res.Body).Decode(&asyncResult); err != nil {
        return nil, err
    }

    if !asyncResult.IsRunning {
        // Completed within timeout
        return &asyncResult.Response, nil
    }

    // Poll for completion
    searchID := asyncResult.ID
    defer deleteAsyncSearch(client, searchID)

    for {
        select {
        case <-ctx.Done():
            return nil, ctx.Err()
        case <-time.After(2 * time.Second):
        }

        // Show progress indicator
        fmt.Fprint(os.Stderr, ".")

        statusRes, err := client.AsyncSearch.Get(
            searchID,
            client.AsyncSearch.Get.WithContext(ctx),
        )
        if err != nil {
            return nil, err
        }
        defer statusRes.Body.Close()

        if err := json.NewDecoder(statusRes.Body).Decode(&asyncResult); err != nil {
            return nil, err
        }

        if !asyncResult.IsRunning {
            fmt.Fprintln(os.Stderr) // newline after dots
            return &asyncResult.Response, nil
        }
    }
}

func deleteAsyncSearch(client *elasticsearch.Client, id string) {
    client.AsyncSearch.Delete(id)
}
```

---

## 10. Response Parsing

### Parse ES Error Responses

```go
func parseESError(res *esapi.Response) error {
    var errBody struct {
        Error struct {
            Type   string `json:"type"`
            Reason string `json:"reason"`
            CausedBy struct {
                Type   string `json:"type"`
                Reason string `json:"reason"`
            } `json:"caused_by"`
        } `json:"error"`
        Status int `json:"status"`
    }

    if err := json.NewDecoder(res.Body).Decode(&errBody); err != nil {
        return fmt.Errorf("elasticsearch returned %s", res.Status())
    }

    // Map to user-friendly messages
    switch errBody.Status {
    case 400:
        if errBody.Error.Type == "search_phase_execution_exception" {
            return fmt.Errorf("query syntax error: %s. Check for leading wildcards or unbalanced quotes", errBody.Error.Reason)
        }
        return fmt.Errorf("bad request: %s", errBody.Error.Reason)
    case 401:
        return fmt.Errorf("authentication required — use -u/--user to provide credentials")
    case 403:
        return fmt.Errorf("access denied: %s", errBody.Error.Reason)
    case 404:
        return fmt.Errorf("no indices found for the given time range — try a broader range with -s")
    case 408:
        return fmt.Errorf("search timed out — try narrowing the time range or adding more filters")
    case 429:
        return fmt.Errorf("cluster is overloaded — please retry in a moment")
    default:
        return fmt.Errorf("elasticsearch error [%d]: %s — %s", errBody.Status, errBody.Error.Type, errBody.Error.Reason)
    }
}
```

### Parse Log Entry from Hit

```go
func parseLogEntry(hit Hit) (*LogEntry, error) {
    var entry LogEntry
    if err := json.Unmarshal(hit.Source, &entry); err != nil {
        return nil, fmt.Errorf("parsing log entry: %w", err)
    }
    return &entry, nil
}
```

---

## 11. Retry & Resilience

The `go-elasticsearch` client has **built-in retry** via config:

```go
cfg := elasticsearch.Config{
    RetryOnStatus: []int{429, 502, 503, 504},
    MaxRetries:    3,
    RetryBackoff: func(attempt int) time.Duration {
        return time.Duration(1<<uint(attempt)) * time.Second
    },
}
```

This handles retries at the HTTP level. For application-level retries (e.g., re-opening a PIT after expiry):

```go
func retryWithBackoff(ctx context.Context, maxRetries int, fn func() error) error {
    var lastErr error
    for i := 0; i < maxRetries; i++ {
        if err := fn(); err != nil {
            lastErr = err
            backoff := time.Duration(1<<uint(i)) * time.Second
            select {
            case <-ctx.Done():
                return ctx.Err()
            case <-time.After(backoff):
            }
            continue
        }
        return nil
    }
    return fmt.Errorf("after %d retries: %w", maxRetries, lastErr)
}
```

---

## 12. Connection Pooling

The Go HTTP client uses connection pooling by default via `http.Transport`:

```go
transport := &http.Transport{
    MaxIdleConns:          100, // Total idle connections
    MaxIdleConnsPerHost:   10,  // Per-host idle connections
    IdleConnTimeout:       90 * time.Second,
    ResponseHeaderTimeout: 10 * time.Minute,
}
```

For kcugrep (single ES cluster target), `MaxIdleConnsPerHost: 10` provides enough parallelism for time-sliced queries without overwhelming the cluster.

---

## 13. Logging & Debugging

### ES Request/Response Logging

```go
import "github.com/elastic/go-elasticsearch/v8/estransport"

cfg := elasticsearch.Config{
    // ...
    Logger: &estransport.TextLogger{
        Output: logFile, // io.Writer — write to ~/.kcugrep_es_trace.log
    },
}
```

Available loggers:
- `estransport.TextLogger` — human readable
- `estransport.JSONLogger` — JSON format
- `estransport.ColorLogger` — colored text (for development)

### kcugrep Logging Strategy

- **Default:** No logging (silent)
- **`--debug`:** Enable ES request/response logging to `~/.kcugrep_debug.log`
- **Always:** Warnings and errors to stderr

```go
var debugLogger *estransport.TextLogger

if debug {
    f, err := os.Create(filepath.Join(os.Getenv("HOME"), ".kcugrep_debug.log"))
    if err == nil {
        debugLogger = &estransport.TextLogger{Output: f}
    }
}

cfg := elasticsearch.Config{
    Logger: debugLogger, // nil if debug is false (no logging)
}
```
