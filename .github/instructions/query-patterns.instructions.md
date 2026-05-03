---
applyTo: "internal/query/**"
---

# Query Building Patterns — `internal/query/`

> Full reference: [.github/skills/elasticsearch-queries.md](../skills/elasticsearch-queries.md)

## Golden Rule: Always Use Bool Query with Proper Clause Placement

```json
{
  "query": {
    "bool": {
      "must":   { "query_string": { "query": "<user_expression>" } },
      "filter": [
        { "range": { "@timestamp": { "gte": "<start>", "lte": "<end>" } } },
        { "term": { "service":  "<service>" } },
        { "term": { "host":     "<host>"    } },
        { "term": { "severity": "<severity>" } },
        { "term": { "region":   "<region>"  } }
      ]
    }
  }
}
```

- `filter` = exact/range matches — **cached**, no scoring overhead. Use for all structured fields.
- `must` = free-text — contributes to relevance score. Use ONLY for `query_string`.
- NEVER embed `service:wfe` or `severity:err` inside `query_string` — that's fragile, uncacheable, and was the skygrep pattern we're replacing.

## query_string Settings (Non-Negotiable)

```go
queryString := map[string]interface{}{
    "query":                <userExpression>,
    "analyze_wildcard":     true,
    "default_operator":     "AND",
    "allow_leading_wildcard": false,  // CRITICAL — leading wildcards are catastrophically expensive
    "default_field":        "message",
    "lenient":              true,
}
```

`allow_leading_wildcard: false` is mandatory. Leading wildcards (`*foo`) cause full-shard scans.

## Field Types for kcugrep

| Field | Type | Correct Query |
|---|---|---|
| `@timestamp` | date | `range` in `filter` |
| `message` | text | `query_string` in `must` |
| `service` | keyword | `term` in `filter` |
| `host` | keyword | `term` in `filter` |
| `severity` | keyword | `term` in `filter` |
| `region` | keyword | `term` in `filter` |

## Time Range Format

```go
rangeFilter := map[string]interface{}{
    "range": map[string]interface{}{
        "@timestamp": map[string]interface{}{
            "gte":    startTime.UTC().Format(time.RFC3339),
            "lte":    endTime.UTC().Format(time.RFC3339),
            "format": "strict_date_optional_time",
        },
    },
}
```

Always use UTC. Document that `--start-time` and `--end-time` are interpreted as UTC.

## Build New Query Every Call

```go
// CORRECT — fresh map every call
func BuildQuery(opts QueryOptions) map[string]interface{} {
    filters := []interface{}{ rangeFilter(opts) }
    if opts.Service  != "" { filters = append(filters, termFilter("service",  opts.Service))  }
    if opts.Host     != "" { filters = append(filters, termFilter("host",     opts.Host))     }
    if opts.Severity != "" { filters = append(filters, termFilter("severity", opts.Severity)) }
    if opts.Region   != "" { filters = append(filters, termFilter("region",   opts.Region))   }

    return map[string]interface{}{
        "query": map[string]interface{}{
            "bool": map[string]interface{}{
                "must":   mustClause(opts.Expression),
                "filter": filters,
            },
        },
        "sort": []interface{}{
            map[string]interface{}{"@timestamp": "asc"},
            map[string]interface{}{"_shard_doc": "asc"},
        },
    }
}
```

NEVER re-use a query map between calls. This was BUG-04 in skygrep.
