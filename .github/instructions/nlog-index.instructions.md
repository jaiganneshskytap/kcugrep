---
applyTo: "internal/index/**"
---

# Index Pattern Logic — `internal/index/`

> Full reference: [.github/skills/nlog-index-structure.md](../skills/nlog-index-structure.md)

## Index Naming Pattern

```
nlog-{color}-{YYYY.MM.DD}-*
```

| Component | Value | Notes |
|---|---|---|
| color | `green` ONLY | red/blue were retired — ENG-56926 |
| date | `YYYY.MM.DD` | One index per day |
| suffix | `-*` | Wildcard to match all shards |

```go
// Correct pattern for a single day
fmt.Sprintf("nlog-green-%s-*", t.UTC().Format("2006.01.02"))

// Errors index
fmt.Sprintf("nlog-errors-%s-*", t.UTC().Format("2006.01.02"))
```

**Never** include `nlog-red-*` or `nlog-blue-*`. Only `green` is active. Including all colors was overloading search as per ENG-56926.

## Multi-Day Range: Generate One Index Per Day

For time ranges spanning multiple days, compute an explicit list of daily indices to avoid scanning irrelevant data:

```go
func IndicesForRange(start, end time.Time) []string {
    var indices []string
    // Normalize to UTC midnight
    day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
    endDay := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)

    for !day.After(endDay) {
        indices = append(indices, fmt.Sprintf("nlog-green-%s-*", day.Format("2006.01.02")))
        day = day.AddDate(0, 0, 1)
    }
    return indices
}
```

Using a specific list is faster than `nlog-green-*` because ES resolves fewer indices.

## Cross-Cluster Search

Some regions live on remote clusters and require a `cluster:index` prefix:

| Region | Cluster Prefix | Example |
|---|---|---|
| tuk1m1, tuk6m1, tuk5m1, tuk5r1 | (none — primary) | `nlog-green-2026.03.29-*` |
| Other regions | `<cluster>:` prefix | `remote1:nlog-green-2026.03.29-*` |

Route to the correct cluster based on `--region` flag. Refer to [nlog-index-structure.md](../skills/nlog-index-structure.md) for the full region → cluster mapping table.

## All Times in UTC

Index names are based on UTC dates. Always convert times to UTC before constructing patterns. A log generated at 11pm local (UTC-5) on March 28 lives in the `2026.03.29` index.
