// Package index builds Elasticsearch index patterns for kcugrep searches.
package index

import (
	"fmt"
	"time"
)

// IndexColor is the nlog index color prefix.
const IndexColor = "green"

// IndexPrefix is the base prefix for nlog indices.
const IndexPrefix = "nlog"

// RemoteClusters maps region names to their CCS remote cluster identifiers.
// Local regions (same cluster) have empty string values — they don't need
// a remote cluster prefix.
var RemoteClusters = map[string]string{
	"us-east":    "",
	"us-west":    "",
	"eu-west":    "eu-west-es",
	"ap-east":    "ap-east-es",
	"au-1":       "au-1-es",
	"westus":     "west-es",
	"westeurope": "westeurope-es",
	"asia":       "asia-es",
}

// BuildPattern constructs the Elasticsearch index pattern(s) for
// the given time range and optional region.
//
// By default (no region) it mirrors Kibana's data view "nlog-green*,*:nlog-green*"
// so that remote cluster (CCS) indices are searched automatically.
//
// For date ranges spanning multiple months, it returns a
// comma-separated list of month-wildcard patterns (e.g.,
// "nlog-green-2024.01.*,*:nlog-green-2024.01.*,...").
//
// With a specific region, patterns are prefixed with that remote cluster
// name only (e.g., "eu-west-es:nlog-green-*").
func BuildPattern(start, end time.Time, region string) string {
	start = start.UTC()
	end = end.UTC()

	localPatterns := buildPatterns(start, end)

	// Specific region: only search that remote cluster
	if region != "" {
		if remote, ok := RemoteClusters[region]; ok && remote != "" {
			ccsPatterns := make([]string, len(localPatterns))
			for i, p := range localPatterns {
				ccsPatterns[i] = remote + ":" + p
			}
			return joinPatterns(ccsPatterns)
		}
		// Region maps to local cluster — fall through to default
	}

	// Default: local + all remote clusters (mirrors Kibana "nlog-green*,*:nlog-green*")
	var all []string
	for _, p := range localPatterns {
		all = append(all, p)           // local
		all = append(all, "*:"+p)      // all remote clusters via CCS wildcard
	}
	return joinPatterns(all)
}

func joinPatterns(patterns []string) string {
	result := ""
	for i, p := range patterns {
		if i > 0 {
			result += ","
		}
		result += p
	}
	return result
}

// buildPatterns generates index patterns for the date range without CCS prefixes.
func buildPatterns(start, end time.Time) []string {
	// Single day: use specific day pattern
	if sameDay(start, end) {
		return []string{dayPattern(start)}
	}

	// Multi-day spanning single month: use month wildcard
	if sameMonth(start, end) {
		return []string{monthPattern(start)}
	}

	// Multi-month: one pattern per calendar month
	seen := map[string]bool{}
	var patterns []string

	current := start
	for !current.After(end) {
		mp := monthPattern(current)
		if !seen[mp] {
			seen[mp] = true
			patterns = append(patterns, mp)
		}
		// Advance to first day of next month
		current = firstDayOfNextMonth(current)
	}

	return patterns
}

// dayPattern returns "nlog-green-YYYY.MM.DD-*"
func dayPattern(t time.Time) string {
	return fmt.Sprintf("%s-%s-%s-*", IndexPrefix, IndexColor, t.Format("2006.01.02"))
}

// monthPattern returns "nlog-green-YYYY.MM.*"
func monthPattern(t time.Time) string {
	return fmt.Sprintf("%s-%s-%s.*", IndexPrefix, IndexColor, t.Format("2006.01"))
}

// sameDay returns true if two times are on the same UTC calendar day.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// sameMonth returns true if two times are in the same UTC calendar month.
func sameMonth(a, b time.Time) bool {
	ay, am, _ := a.UTC().Date()
	by, bm, _ := b.UTC().Date()
	return ay == by && am == bm
}

// firstDayOfNextMonth returns midnight on the first day of the next month.
func firstDayOfNextMonth(t time.Time) time.Time {
	y, m, _ := t.UTC().Date()
	if m == 12 {
		y++
		m = 1
	} else {
		m++
	}
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}

// ValidateRegion checks if the given region name is known.
// Returns an error with known region names if invalid.
func ValidateRegion(region string) error {
	if region == "" {
		return nil
	}
	if _, ok := RemoteClusters[region]; ok {
		return nil
	}

	known := make([]string, 0, len(RemoteClusters))
	for k := range RemoteClusters {
		known = append(known, k)
	}
	return fmt.Errorf("unknown region %q — known regions: %v", region, known)
}

// HoursForRange returns the total number of hours in a time range.
// Used for deciding whether to use parallel queries.
func HoursForRange(start, end time.Time) float64 {
	return end.Sub(start).Hours()
}
