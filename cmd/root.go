// Package cmd implements the kcugrep command-line interface using cobra.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/kyndryl/kcugrep/internal/client"
	"github.com/kyndryl/kcugrep/internal/index"
	"github.com/kyndryl/kcugrep/internal/output"
	"github.com/kyndryl/kcugrep/internal/query"
	"github.com/kyndryl/kcugrep/internal/search"
)

// Version info — populated at build time via ldflags from main.go.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// SetVersionInfo lets main.go inject build-time version data.
func SetVersionInfo(v, c, d string) {
	version = v
	commit = c
	date = d
}

// --- Flag variables ---
var (
	// Connection flags
	flagURL      string
	flagEnv      string
	flagUser     string
	flagPassword string
	flagTLSSkip  bool

	// Search flags
	flagContext    string
	flagService    []string
	flagHost       []string
	flagSeverity   []string
	flagRegion     string
	flagStartTime  string
	flagEndTime    string
	flagDay        string
	flagSortOrder  string
	flagPageSize   int
	flagResultSize int

	// Mode flags
	flagFollow   bool
	flagCount    bool
	flagJSON     bool
	flagAdvanced bool
	flagDebug    bool

	// Output flags
	flagNoColor bool
	flagFields  []string
)

// rootCmd is the base command when called without any subcommands.
var rootCmd = &cobra.Command{
	Use:   "kcugrep [flags] [SEARCH_CONTEXT]",
	Short: "Search Kyndryl Cloud Uplift nlog Elasticsearch clusters",
	Long: `kcugrep — Kyndryl Cloud Uplift grep

Search nlog Elasticsearch clusters for log records. Supports full Lucene
query_string syntax, time-range filtering, severity/service/host filtering,
parallel queries for large time windows, and --follow mode.

Examples:
  # Search the last hour for errors on the auth service
  kcugrep --env prod --service auth --severity error "login failed"

  # Tail logs in real-time
  kcugrep --env prod --service payment --follow

  # Count matching logs over a date range
  kcugrep --env prod --start 2024-01-01 --end 2024-01-07 --count "timeout"

  # Search a specific cluster URL
  kcugrep --url https://mycluster.example.com "OOMKilled"
  # Time format examples (all equivalent to --start):
  #   -1h  -30m  -7d  -2w
  #   "5 minutes ago"  "2 hours ago"  "7 days ago"  "1 month ago"
  #   today  yesterday
  #   2024-01-15  2024-01-15T08:00:00  2024-01-15T08:00:00PDT  03-20-2018`,
	Version:       fmt.Sprintf("%s (commit: %s, built: %s)", version, commit, date),
	SilenceUsage:  true,
	SilenceErrors: true,
	Args:          cobra.MaximumNArgs(1),
	RunE:          runSearch,
}

// Execute runs the root command and exits on error.
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	// Connection flags
	rootCmd.Flags().StringVarP(&flagURL, "url", "u", "", "Elasticsearch URL (overrides --env)")
	rootCmd.Flags().StringVarP(&flagEnv, "env", "e", "prod", "Environment: prod, test, integ")
	rootCmd.Flags().StringVarP(&flagUser, "user", "U", "", "Username for authentication")
	rootCmd.Flags().StringVarP(&flagPassword, "password", "P", "", "Password (prefer env var KCUGREP_PASSWORD)")
	rootCmd.Flags().BoolVar(&flagTLSSkip, "tls-skip-verify", true, "Disable TLS certificate verification (default true: Skytap certs are non-standard)")

	// Search scope flags
	rootCmd.Flags().StringSliceVarP(&flagService, "service", "s", nil, "Filter by service name (repeatable)")
	rootCmd.Flags().StringSliceVarP(&flagHost, "host", "H", nil, "Filter by hostname (repeatable)")
	rootCmd.Flags().StringSliceVarP(&flagSeverity, "severity", "S", nil, "Filter by severity: debug,info,notice,warn,error,crit,alert")
	rootCmd.Flags().StringVarP(&flagRegion, "region", "r", "", "Filter by region (also selects CCS remote cluster)")
	rootCmd.Flags().StringVarP(&flagStartTime, "start", "b", "", "Start time. Formats: -1h, -7d, -2w, \"5 minutes ago\", \"2 hours ago\", today, yesterday, 2024-01-15, 2024/01/15, 2024-01-15T08:00:00, 2024-01-15T08:00:00PDT, 03-20-2018")
	rootCmd.Flags().StringVarP(&flagEndTime, "end", "B", "", "End time (default: now). Same formats as --start")
	rootCmd.Flags().StringVar(&flagSortOrder, "sort", "asc", "Sort order for results: asc or desc")
	rootCmd.Flags().IntVar(&flagPageSize, "page-size", search.DefaultPageSize, "Results per page (PIT pagination)")
	rootCmd.Flags().StringSliceVar(&flagFields, "fields", nil, "Comma-separated source fields to return (default: all)")

	// Mode flags
	rootCmd.Flags().BoolVarP(&flagFollow, "follow", "f", false, "Tail logs in real-time (poll every 5s)")
	rootCmd.Flags().BoolVarP(&flagCount, "count", "c", false, "Print total count instead of log records")
	rootCmd.Flags().BoolVarP(&flagJSON, "json", "j", false, "Output raw JSON lines instead of human-readable format")
	rootCmd.Flags().BoolVarP(&flagAdvanced, "advanced", "A", false, "Raw Lucene mode: pass query string directly without escaping (enables field:value, AND/OR/NOT operators)")
	rootCmd.Flags().StringVar(&flagDay, "day", "", "Search a full calendar day: today, yesterday, 2024-01-15 (sets --start and --end to that day; cannot combine with --start/--end)")
	rootCmd.Flags().IntVar(&flagResultSize, "limit", 0, "Stop after this many results (0 = unlimited)")

	// Output flags
	rootCmd.Flags().BoolVar(&flagNoColor, "no-color", false, "Disable ANSI color output")
	rootCmd.Flags().BoolVarP(&flagDebug, "debug", "d", false, "Enable debug/verbose output")

	// Mutual exclusions
	rootCmd.MarkFlagsMutuallyExclusive("follow", "count")
	rootCmd.MarkFlagsMutuallyExclusive("url", "env")
}

// runSearch is the main command handler.
func runSearch(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- Resolve search context (positional arg) ---
	if len(args) > 0 {
		flagContext = args[0]
	}

	// --- Validate inputs BEFORE connecting ---
	if err := index.ValidateRegion(flagRegion); err != nil {
		return err
	}

	// --- Resolve time range ---
	var startTime, endTime time.Time
	if flagDay != "" {
		if flagStartTime != "" || flagEndTime != "" {
			return fmt.Errorf("--day cannot be combined with --start or --end")
		}
		now := time.Now().UTC()
		day, err := parseTime(flagDay, now)
		if err != nil {
			return fmt.Errorf("--day: %w", err)
		}
		startTime = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		endTime = time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 999000000, time.UTC)
	} else {
		var err error
		startTime, endTime, err = resolveTimeRange(flagStartTime, flagEndTime)
		if err != nil {
			return fmt.Errorf("invalid time range: %w", err)
		}
	}

	// --- Resolve URL ---
	esURL, err := resolveURL()
	if err != nil {
		return err
	}

	// --- Resolve credentials (env vars take precedence over flags) ---
	user := flagUser
	password := flagPassword
	if v := os.Getenv("KCUGREP_USER"); v != "" {
		user = v
	}
	if v := os.Getenv("KCUGREP_PASSWORD"); v != "" {
		password = v
	}

	// --- Connect to ES ---
	if flagDebug {
		fmt.Fprintf(os.Stderr, "debug: connecting to %s\n", esURL)
	}

	esCfg := client.Config{
		Address:       esURL,
		User:          user,
		Password:      password,
		TLSSkipVerify: flagTLSSkip,
		Debug:         flagDebug,
	}

	es, info, err := client.NewClient(ctx, esCfg)
	if err != nil {
		return err
	}

	if flagDebug {
		fmt.Fprintf(os.Stderr, "debug: connected to cluster %q (ES %s)\n", info.ClusterName, info.Version)
	}

	// --- Build index pattern ---
	indexPattern := index.BuildPattern(startTime, endTime, flagRegion)
	if flagDebug {
		fmt.Fprintf(os.Stderr, "debug: using index pattern: %s\n", indexPattern)
	}

	// --- Build query params ---
	params := query.Params{
		Context:      flagContext,
		Services:     flagService,
		Hosts:        flagHost,
		Severities:   flagSeverity,
		Region:       flagRegion,
		StartTime:    startTime,
		EndTime:      endTime,
		SortOrder:    flagSortOrder,
		SourceFields: flagFields,
		Advanced:     flagAdvanced,
	}

	opts := search.SearchOptions{
		Index:    indexPattern,
		Params:   params,
		PageSize: flagPageSize,
	}

	// --- Output formatter ---
	outFormat := output.FormatHuman
	if flagJSON {
		outFormat = output.FormatJSON
	}
	formatter := output.NewFormatter(outFormat, flagNoColor)

	// --- Execute: count / follow / search ---
	switch {
	case flagCount:
		count, err := search.Count(ctx, es, opts)
		if err != nil {
			return err
		}
		formatter.PrintCount(indexPattern, count)

	case flagFollow:
		fmt.Fprintf(os.Stderr, "Following logs (Ctrl-C to stop)...\n")
		err = search.Follow(ctx, es, opts, func(hit search.Hit) bool {
			formatter.PrintHit(hit)
			return true
		})
		if err != nil && err != context.Canceled {
			return err
		}

	default:
		total := 0
		err = search.Run(ctx, es, opts, func(hit search.Hit) bool {
			select {
			case <-ctx.Done():
				return false
			default:
			}
			formatter.PrintHit(hit)
			total++
			if flagResultSize > 0 && total >= flagResultSize {
				return false // stop after limit
			}
			return true
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// resolveURL returns the full Elasticsearch URL from flags or environment map.
func resolveURL() (string, error) {
	if flagURL != "" {
		return flagURL, nil
	}

	url, ok := client.Environments[strings.ToLower(flagEnv)]
	if !ok {
		known := make([]string, 0, len(client.Environments))
		for k := range client.Environments {
			known = append(known, k)
		}
		return "", fmt.Errorf("unknown environment %q — known: %v", flagEnv, known)
	}

	return url, nil
}

// resolveTimeRange parses the --start and --end flag strings into time.Time values.
// Supports:
//   - Relative offsets: -1h, -30m, -7d, -2w
//   - Natural language: "5 minutes ago", today, yesterday
//   - Date only: 2024-01-15 (treated as start-of-day UTC)
//   - Date+time: 2024-01-15T08:00:00
//   - Empty string: start defaults to -1h, end defaults to now
func resolveTimeRange(startStr, endStr string) (time.Time, time.Time, error) {
	now := time.Now().UTC()

	// Default end time
	endTime := now
	if endStr != "" {
		var err error
		endTime, err = parseTime(endStr, now)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("end time: %w", err)
		}
	}

	// Default start time: 1 hour ago
	startTime := now.Add(-1 * time.Hour)
	if startStr != "" {
		var err error
		startTime, err = parseTime(startStr, now)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("start time: %w", err)
		}
	}

	if !startTime.Before(endTime) {
		return time.Time{}, time.Time{}, fmt.Errorf("start time %v must be before end time %v", startTime, endTime)
	}

	return startTime, endTime, nil
}

// parseTime converts a time string to time.Time.
// Supports:
//   - Relative short:    -1h, -30m, -7d, -2w
//   - Natural language:  "5 minutes ago", "2 hours ago", "7 days ago", "1 week ago"
//   - Special:           "today", "yesterday"
//   - ISO date/datetime: 2024-01-15, 2024-01-15T08:00:00
//   - US date format:    03-20-2018 (MM-DD-YYYY), 03/20/2018
func parseTime(s string, now time.Time) (time.Time, error) {
	lower := strings.ToLower(strings.TrimSpace(s))

	// Special keywords
	switch lower {
	case "today", "now":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), nil
	case "yesterday":
		y := now.AddDate(0, 0, -1)
		return time.Date(y.Year(), y.Month(), y.Day(), 0, 0, 0, 0, time.UTC), nil
	}

	// Natural language: "N unit ago"  (e.g. "5 minutes ago", "7 days ago", "1 week ago")
	if strings.HasSuffix(lower, " ago") {
		return parseNaturalAgo(strings.TrimSuffix(lower, " ago"), now)
	}

	// Relative short offset: -1h, -30m, -7d, -2w
	if strings.HasPrefix(s, "-") {
		return parseRelative(s, now)
	}

	// ISO and standard date/datetime formats (includes YYYY/MM/DD slash variant)
	formats := []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"2006/01/02",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), nil
		}
	}

	// US date formats: MM-DD-YYYY or MM/DD/YYYY
	usFormats := []string{"01-02-2006", "01/02/2006"}
	for _, f := range usFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), nil
		}
	}

	// US named timezone abbreviations: 2020-04-12T07:27:00PDT, 2020-04-12T07:27:00PST, etc.
	// Strip the TZ suffix, parse as datetime, then apply the UTC offset manually.
	if t, err := parseWithNamedTZ(s); err == nil {
		return t, nil
	}

	return time.Time{}, fmt.Errorf("unrecognised time format %q (try: -1h, -7d, \"5 minutes ago\", 2024-01-15, 2024-01-15T08:00:00)", s)
}

// parseNaturalAgo parses "N unit" from a string like "5 minutes" or "7 days".
func parseNaturalAgo(s string, now time.Time) (time.Time, error) {
	parts := strings.Fields(s)
	if len(parts) != 2 {
		return time.Time{}, fmt.Errorf("unrecognised natural time %q (expected \"N unit ago\")", s+" ago")
	}

	var n int64
	if _, err := fmt.Sscanf(parts[0], "%d", &n); err != nil {
		return time.Time{}, fmt.Errorf("unrecognised natural time %q", s+" ago")
	}

	unit := strings.TrimSuffix(parts[1], "s") // normalise plural: minutes → minute
	switch unit {
	case "second":
		return now.Add(-time.Duration(n) * time.Second), nil
	case "minute":
		return now.Add(-time.Duration(n) * time.Minute), nil
	case "hour":
		return now.Add(-time.Duration(n) * time.Hour), nil
	case "day":
		return now.AddDate(0, 0, -int(n)), nil
	case "week":
		return now.AddDate(0, 0, -int(n)*7), nil
	case "month":
		return now.AddDate(0, -int(n), 0), nil
	case "year":
		return now.AddDate(-int(n), 0, 0), nil
	default:
		return time.Time{}, fmt.Errorf("unknown time unit %q in %q", parts[1], s+" ago")
	}
}

// parseRelative parses relative duration strings like -1h, -7d, -2w, -30m.
func parseRelative(s string, now time.Time) (time.Time, error) {
	if len(s) < 2 {
		return time.Time{}, fmt.Errorf("invalid relative time %q", s)
	}

	suffix := s[len(s)-1]
	numberStr := s[1 : len(s)-1]
	var n int64
	if _, err := fmt.Sscanf(numberStr, "%d", &n); err != nil {
		return time.Time{}, fmt.Errorf("invalid relative time %q", s)
	}

	switch suffix {
	case 'm':
		return now.Add(-time.Duration(n) * time.Minute), nil
	case 'h':
		return now.Add(-time.Duration(n) * time.Hour), nil
	case 'd':
		return now.Add(-time.Duration(n) * 24 * time.Hour), nil
	case 'w':
		return now.Add(-time.Duration(n) * 7 * 24 * time.Hour), nil
	default:
		return time.Time{}, fmt.Errorf("unknown time unit %q in %q (use m, h, d, w)", string(suffix), s)
	}
}

// namedTZOffsets maps common US/UTC timezone abbreviations to their UTC offsets in hours.
var namedTZOffsets = map[string]int{
	"UTC": 0, "GMT": 0,
	"PST": -8, "PDT": -7,
	"MST": -7, "MDT": -6,
	"CST": -6, "CDT": -5,
	"EST": -5, "EDT": -4,
}

// parseWithNamedTZ handles datetimes like "2020-04-12T07:27:00PDT".
func parseWithNamedTZ(s string) (time.Time, error) {
	// Try stripping 3-letter TZ suffix
	for tz, offset := range namedTZOffsets {
		if strings.HasSuffix(strings.ToUpper(s), tz) {
			base := s[:len(s)-len(tz)]
			formats := []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04"}
			for _, f := range formats {
				if t, err := time.Parse(f, base); err == nil {
					// Shift from named TZ to UTC
					return t.Add(time.Duration(-offset) * time.Hour), nil
				}
			}
		}
	}
	return time.Time{}, fmt.Errorf("no named TZ match")
}
