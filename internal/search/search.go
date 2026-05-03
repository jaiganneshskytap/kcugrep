// Package search implements Elasticsearch query execution for kcugrep.
// It provides:
//   - Serial PIT + search_after pagination for short time ranges
//   - Parallel time-sliced goroutines for ranges > 24 hours
//   - Follow/tail mode with polling
//   - Hit count via the ES Count API
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/kyndryl/kcugrep/internal/query"
)

const (
	// DefaultPageSize is the number of hits per page for PIT searches.
	DefaultPageSize = 500

	// FollowPollInterval is the delay between polls in --follow mode.
	FollowPollInterval = 5 * time.Second

	// PITKeepAlive is how long to keep the PIT context alive between pages.
	PITKeepAlive = "5m"
)

// Hit represents a single log record returned from Elasticsearch.
type Hit struct {
	Index     string
	ID        string
	Source    map[string]interface{}
	SortVals  []interface{} // search_after cursor values
}

// SearchOptions configures a search or count operation.
type SearchOptions struct {
	Index    string // index pattern (may include CCS prefix and wildcards)
	Params   query.Params
	PageSize int // 0 = use DefaultPageSize
}

// SearchFunc is a callback called for each page of hits.
// Return false to stop iteration early.
type HitFunc func(hit Hit) (continueIter bool)

// Run executes a full paginated search, calling fn for every hit.
// For ranges > 24 hours it automatically uses parallel daily slices.
func Run(ctx context.Context, es *elasticsearch.Client, opts SearchOptions, fn HitFunc) error {
	size := opts.PageSize
	if size == 0 {
		size = DefaultPageSize
	}

	hours := opts.Params.EndTime.Sub(opts.Params.StartTime).Hours()
	if hours > 24 && !opts.Params.StartTime.IsZero() {
		return runParallel(ctx, es, opts, size, fn)
	}

	return runSerial(ctx, es, opts.Index, opts.Params, size, fn)
}

// Count returns the total number of hits matching the query (uses Count API, not search).
func Count(ctx context.Context, es *elasticsearch.Client, opts SearchOptions) (int64, error) {
	qBody := query.BuildCount(opts.Params)
	bodyBytes, err := json.Marshal(qBody)
	if err != nil {
		return 0, fmt.Errorf("marshalling count query: %w", err)
	}

	res, err := es.Count(
		es.Count.WithContext(ctx),
		es.Count.WithIndex(opts.Index),
		es.Count.WithBody(bytes.NewReader(bodyBytes)),
	)
	if err != nil {
		return 0, fmt.Errorf("count request: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		return 0, fmt.Errorf("count error [%s]: %s", res.Status(), string(body))
	}

	var result struct {
		Count int64 `json:"count"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("parsing count response: %w", err)
	}

	return result.Count, nil
}

// Follow continuously polls for new log entries matching the query.
// It tracks the last seen sort cursor and fetches only newer records on each poll.
// Blocks until ctx is cancelled.
func Follow(ctx context.Context, es *elasticsearch.Client, opts SearchOptions, fn HitFunc) error {
	size := opts.PageSize
	if size == 0 {
		size = DefaultPageSize
	}

	// Start from now (or the supplied EndTime) and search forward
	if opts.Params.SortOrder == "" {
		opts.Params.SortOrder = "asc"
	}

	var lastCursor []interface{}

	for {
		// Update start time to now for each poll (keep end open)
		if lastCursor == nil {
			opts.Params.StartTime = time.Now().UTC().Add(-10 * time.Second)
		}

		// Open a PIT for this poll window
		pitID, err := openPIT(ctx, es, opts.Index)
		if err != nil {
			return fmt.Errorf("opening PIT for follow: %w", err)
		}

		cursor, err := fetchPage(ctx, es, pitID, opts.Params, size, lastCursor, fn)
		if err != nil {
			_ = closePIT(ctx, es, pitID)
			return err
		}
		if cursor != nil {
			lastCursor = cursor
		}
		_ = closePIT(ctx, es, pitID)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(FollowPollInterval):
		}
	}
}

// --- internal helpers ---

// runSerial executes a PIT + search_after loop for a single index/time window.
func runSerial(ctx context.Context, es *elasticsearch.Client, index string, params query.Params, size int, fn HitFunc) error {
	if params.SortOrder == "" {
		params.SortOrder = "asc"
	}

	pitID, err := openPIT(ctx, es, index)
	if err != nil {
		return err
	}
	defer func() { _ = closePIT(ctx, es, pitID) }()

	var cursor []interface{}
	for {
		newCursor, err := fetchPage(ctx, es, pitID, params, size, cursor, fn)
		if err != nil {
			return err
		}
		if newCursor == nil {
			break // No more results
		}
		cursor = newCursor
	}

	return nil
}

// runParallel slices the time range into daily windows and runs them concurrently.
func runParallel(ctx context.Context, es *elasticsearch.Client, opts SearchOptions, size int, fn HitFunc) error {
	slices := query.SliceTimeRange(opts.Params.StartTime, opts.Params.EndTime)
	if len(slices) == 0 {
		return runSerial(ctx, es, opts.Index, opts.Params, size, fn)
	}

	type result struct {
		err error
	}

	// Channel for ordered output: each goroutine sends hits in order
	hitsChan := make(chan []Hit, len(slices))
	errChan := make(chan error, len(slices))

	for _, sl := range slices {
		sl := sl // capture
		go func() {
			sliceParams := opts.Params
			sliceParams.StartTime = sl.Start
			sliceParams.EndTime = sl.End
			if sliceParams.SortOrder == "" {
				sliceParams.SortOrder = "asc"
			}

			var pageHits []Hit
			collectFn := func(h Hit) bool {
				pageHits = append(pageHits, h)
				return true
			}

			err := runSerial(ctx, es, sl.Index, sliceParams, size, collectFn)
			if err != nil {
				errChan <- err
				return
			}
			hitsChan <- pageHits
		}()
	}

	// Collect all slice results
	allSliceHits := make([][]Hit, len(slices))
	for i := range slices {
		select {
		case hits := <-hitsChan:
			allSliceHits[i] = hits
		case err := <-errChan:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Deliver hits in time order
	for _, sliceHits := range allSliceHits {
		for _, h := range sliceHits {
			if !fn(h) {
				return nil
			}
		}
	}

	return nil
}

// openPIT opens a Point-In-Time context on the given index pattern.
// Returns the PIT ID string.
func openPIT(ctx context.Context, es *elasticsearch.Client, index string) (string, error) {
	res, err := es.OpenPointInTime(
		[]string{index},
		PITKeepAlive,
		es.OpenPointInTime.WithContext(ctx),
	)
	if err != nil {
		return "", fmt.Errorf("opening PIT on %s: %w", index, err)
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		return "", fmt.Errorf("PIT open error [%s]: %s", res.Status(), string(body))
	}

	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("parsing PIT response: %w", err)
	}

	return result.ID, nil
}

// closePIT deletes a PIT context by ID.
func closePIT(ctx context.Context, es *elasticsearch.Client, pitID string) error {
	body := map[string]interface{}{"id": pitID}
	bodyBytes, _ := json.Marshal(body)

	res, err := es.ClosePointInTime(
		es.ClosePointInTime.WithContext(ctx),
		es.ClosePointInTime.WithBody(bytes.NewReader(bodyBytes)),
	)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return nil
}

// fetchPage executes one search page using PIT + search_after.
// Returns the new sort cursor for the next page, or nil if there are no more results.
func fetchPage(ctx context.Context, es *elasticsearch.Client, pitID string, params query.Params, size int, cursor []interface{}, fn HitFunc) ([]interface{}, error) {
	qBody := query.Build(params)

	// Use PIT in the query body (not index in the URL)
	qBody["pit"] = map[string]interface{}{
		"id":         pitID,
		"keep_alive": PITKeepAlive,
	}
	qBody["size"] = size

	// Add search_after cursor if we have one
	if len(cursor) > 0 {
		qBody["search_after"] = cursor
	}

	// Do NOT pass index to the search request when using PIT
	// (the PIT already encodes the index)
	bodyBytes, err := json.Marshal(qBody)
	if err != nil {
		return nil, fmt.Errorf("marshalling query: %w", err)
	}

	res, err := es.Search(
		es.Search.WithContext(ctx),
		es.Search.WithBody(bytes.NewReader(bodyBytes)),
	)
	if err != nil {
		return nil, fmt.Errorf("search request: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(res.Body)
		return nil, fmt.Errorf("search error [%s]: %s", res.Status(), string(body))
	}

	var page struct {
		Hits struct {
			Hits []struct {
				Index  string                 `json:"_index"`
				ID     string                 `json:"_id"`
				Source map[string]interface{} `json:"_source"`
				Sort   []interface{}          `json:"sort"`
			} `json:"hits"`
		} `json:"hits"`
	}

	if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
		return nil, fmt.Errorf("parsing search response: %w", err)
	}

	hits := page.Hits.Hits
	if len(hits) == 0 {
		return nil, nil // No more pages
	}

	for _, h := range hits {
		hit := Hit{
			Index:    h.Index,
			ID:       h.ID,
			Source:   h.Source,
			SortVals: h.Sort,
		}
		if !fn(hit) {
			return nil, nil // Caller wants to stop
		}
	}

	// Return cursor from last hit for next page
	last := hits[len(hits)-1]
	if len(last.Sort) == 0 {
		return nil, nil
	}

	return last.Sort, nil
}
