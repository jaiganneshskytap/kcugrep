// Package query builds Elasticsearch query DSL for kcugrep searches.
package query

import (
	"fmt"
	"strings"
	"time"
)

// Params holds all the search parameters that affect query construction.
type Params struct {
	Context       string   // Free-text search string (Lucene query_string)
	Services      []string // Service names to filter on
	Hosts         []string // Hostnames to filter on
	Severities    []string // Severity levels (info, warn, error, etc.)
	Region        string   // Region filter
	StartTime     time.Time
	EndTime       time.Time
	SortOrder     string   // "asc" or "desc"
	SourceFields  []string // Fields to include in _source (empty = all)
	Advanced      bool     // Raw Lucene mode: skip auto-escaping, pass Context directly
}

// Build constructs the complete Elasticsearch query body as a map.
// Uses bool query with:
//   - must: query_string (free-text context search)
//   - filter: term filters for service, host, severity, region + time range
//
// Filter context is used for exact-match fields because they don't need
// scoring and benefit from caching.
func Build(p Params) map[string]interface{} {
	body := map[string]interface{}{}
	boolQuery := map[string]interface{}{}

	// --- must clause: free-text search ---
	if p.Context != "" {
		var queryStr string
		if p.Advanced {
			queryStr = p.Context // raw Lucene: no escaping
		} else {
			queryStr = escapeLucene(p.Context)
		}
		boolQuery["must"] = []map[string]interface{}{
			{
				"query_string": map[string]interface{}{
					"query":            queryStr,
					"default_operator": "AND",
					"analyze_wildcard": true,
				},
			},
		}
	} else {
		boolQuery["must"] = []map[string]interface{}{
			{"match_all": map[string]interface{}{}},
		}
	}

	// --- filter clause: exact-match and range filters ---
	filters := buildFilters(p)
	if len(filters) > 0 {
		boolQuery["filter"] = filters
	}

	body["query"] = map[string]interface{}{
		"bool": boolQuery,
	}

	// Sort: by @timestamp then _shard_doc for search_after tiebreaker
	body["sort"] = []map[string]interface{}{
		{"@timestamp": map[string]interface{}{"order": p.SortOrder}},
		{"_shard_doc": map[string]interface{}{"order": p.SortOrder}},
	}

	// Source filtering
	if len(p.SourceFields) > 0 {
		body["_source"] = p.SourceFields
	}

	return body
}

// BuildCount constructs a query body for the Count API (no sort, no _source).
func BuildCount(p Params) map[string]interface{} {
	body := map[string]interface{}{}
	boolQuery := map[string]interface{}{}

	if p.Context != "" {
		var queryStr string
		if p.Advanced {
			queryStr = p.Context
		} else {
			queryStr = escapeLucene(p.Context)
		}
		boolQuery["must"] = []map[string]interface{}{
			{
				"query_string": map[string]interface{}{
					"query":            queryStr,
					"default_operator": "AND",
					"analyze_wildcard": true,
				},
			},
		}
	} else {
		boolQuery["must"] = []map[string]interface{}{
			{"match_all": map[string]interface{}{}},
		}
	}

	filters := buildFilters(p)
	if len(filters) > 0 {
		boolQuery["filter"] = filters
	}

	body["query"] = map[string]interface{}{
		"bool": boolQuery,
	}

	return body
}

// buildFilters constructs the filter clause array.
func buildFilters(p Params) []map[string]interface{} {
	var filters []map[string]interface{}

	// Time range filter
	if !p.StartTime.IsZero() || !p.EndTime.IsZero() {
		rangeFilter := map[string]interface{}{}
		if !p.StartTime.IsZero() {
			rangeFilter["gte"] = p.StartTime.Format(time.RFC3339)
		}
		if !p.EndTime.IsZero() {
			rangeFilter["lte"] = p.EndTime.Format(time.RFC3339)
		}
		rangeFilter["format"] = "strict_date_optional_time"
		filters = append(filters, map[string]interface{}{
			"range": map[string]interface{}{
				"@timestamp": rangeFilter,
			},
		})
	}

	// Service filter: use terms query for multiple values
	if len(p.Services) > 0 {
		if len(p.Services) == 1 {
			filters = append(filters, map[string]interface{}{
				"term": map[string]interface{}{
					"service": p.Services[0],
				},
			})
		} else {
			filters = append(filters, map[string]interface{}{
				"terms": map[string]interface{}{
					"service": p.Services,
				},
			})
		}
	}

	// Host filter
	if len(p.Hosts) > 0 {
		if len(p.Hosts) == 1 {
			filters = append(filters, map[string]interface{}{
				"term": map[string]interface{}{
					"host": p.Hosts[0],
				},
			})
		} else {
			filters = append(filters, map[string]interface{}{
				"terms": map[string]interface{}{
					"host": p.Hosts,
				},
			})
		}
	}

	// Severity filter
	if len(p.Severities) > 0 {
		if len(p.Severities) == 1 {
			filters = append(filters, map[string]interface{}{
				"term": map[string]interface{}{
					"severity": p.Severities[0],
				},
			})
		} else {
			filters = append(filters, map[string]interface{}{
				"terms": map[string]interface{}{
					"severity": p.Severities,
				},
			})
		}
	}

	// Region filter
	if p.Region != "" {
		filters = append(filters, map[string]interface{}{
			"term": map[string]interface{}{
				"region": p.Region,
			},
		})
	}

	return filters
}

// escapeLucene escapes special Lucene query_string characters.
// Characters escaped: + - = && || > < ! ( ) { } [ ] ^ " ~ * ? : \ /
// This prevents accidentally triggering Lucene syntax when the user
// intends a literal search.
func escapeLucene(s string) string {
	// Characters that need escaping in Lucene query_string syntax
	specials := []string{
		`\`, `/`, `+`, `-`, `=`, `!`, `(`, `)`,
		`{`, `}`, `[`, `]`, `^`, `"`, `~`, `*`,
		`?`, `:`, `>`, `<`,
	}

	result := s
	for _, c := range specials {
		result = strings.ReplaceAll(result, c, `\`+c)
	}

	// Handle && and || (two-char operators)
	result = strings.ReplaceAll(result, "&&", `\&&`)
	result = strings.ReplaceAll(result, "||", `\||`)

	return result
}

// TimeSlice represents a time window for parallel searches.
type TimeSlice struct {
	Start time.Time
	End   time.Time
	Index string // Pre-computed index pattern for this slice
}

// SliceTimeRange divides a time range into daily slices for parallel querying.
// Each slice covers one calendar day (UTC). Returns nil if the range is
// less than 1 day (no need to parallelize).
func SliceTimeRange(start, end time.Time) []TimeSlice {
	start = start.UTC()
	end = end.UTC()

	duration := end.Sub(start)
	if duration < 24*time.Hour {
		return nil // No need to parallelize short ranges
	}

	var slices []TimeSlice

	current := start
	for current.Before(end) {
		sliceEnd := time.Date(current.Year(), current.Month(), current.Day()+1, 0, 0, 0, 0, time.UTC)
		if sliceEnd.After(end) {
			sliceEnd = end
		}

		slices = append(slices, TimeSlice{
			Start: current,
			End:   sliceEnd,
			Index: fmt.Sprintf("nlog-green-%s-*", current.Format("2006.01.02")),
		})

		current = sliceEnd
	}

	return slices
}
