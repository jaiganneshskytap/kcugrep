// Package output formats and prints log hits for kcugrep.
// It provides:
//   - Human-readable columnar format (default)
//   - Raw JSON format (--json flag)
//   - Severity-based ANSI color coding
//   - NO_COLOR env var support and pipe detection
package output

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/kyndryl/kcugrep/internal/search"
)

// Format controls what output style to use.
type Format int

const (
	FormatHuman Format = iota // Default colorized columnar output
	FormatJSON                // Raw JSON per line (--json)
)

// Formatter handles writing hits to stdout.
type Formatter struct {
	format      Format
	colorized   bool
	severityFns map[string]func(string, ...interface{}) string
	unknownFn   func(string, ...interface{}) string
}

// NewFormatter creates a Formatter configured from environment and flags.
// Color is disabled automatically when:
//   - NO_COLOR env var is set (any value)
//   - stdout is not a terminal (piped/redirected)
//   - noColor flag is explicitly true
func NewFormatter(format Format, noColor bool) *Formatter {
	useColor := !noColor && isTerminal() && !hasNoColorEnv()

	f := &Formatter{
		format:    format,
		colorized: useColor,
	}

	f.severityFns = buildSeverityColors(useColor)
	if useColor {
		f.unknownFn = color.New(color.FgHiWhite).SprintfFunc()
	} else {
		f.unknownFn = fmt.Sprintf
	}

	return f
}

// PrintHit writes a single search hit to stdout.
func (f *Formatter) PrintHit(hit search.Hit) {
	switch f.format {
	case FormatJSON:
		f.printJSON(hit)
	default:
		f.printHuman(hit)
	}
}

// PrintCount writes a count result to stdout.
func (f *Formatter) PrintCount(index string, count int64) {
	fmt.Printf("%s: %d\n", index, count)
}

// printHuman formats a hit as a human-readable line:
// TIMESTAMP [SEVERITY] SERVICE HOST - MESSAGE
func (f *Formatter) printHuman(hit search.Hit) {
	src := hit.Source

	ts := extractString(src, "@timestamp")
	severity := extractString(src, "severity")
	service := extractString(src, "service")
	host := extractString(src, "host")
	msg := extractString(src, "message")

	// Format timestamp as a shorter form if it's RFC3339
	ts = formatTimestamp(ts)

	// Build the line
	severityTag := fmt.Sprintf("[%s]", strings.ToUpper(severity))
	line := fmt.Sprintf("%s %s %s %s - %s", ts, severityTag, service, host, msg)

	// Apply color based on severity
	if f.colorized {
		colorFn, ok := f.severityFns[strings.ToLower(severity)]
		if !ok {
			colorFn = f.unknownFn
		}
		fmt.Println(colorFn("%s", line))
	} else {
		fmt.Println(line)
	}
}

// printJSON writes the raw _source as a JSON line.
func (f *Formatter) printJSON(hit search.Hit) {
	b, err := json.Marshal(hit.Source)
	if err != nil {
		fmt.Fprintf(os.Stderr, "json marshal error: %v\n", err)
		return
	}
	fmt.Println(string(b))
}

// buildSeverityColors maps severity strings to color functions.
// Follows the nlog severity palette:
//   - alert, crit, critical, error, err → bold red
//   - warn, warning                     → yellow
//   - notice, info                      → white (default)
//   - debug                             → dark gray/faint
func buildSeverityColors(enabled bool) map[string]func(string, ...interface{}) string {
	if !enabled {
		plain := fmt.Sprintf
		return map[string]func(string, ...interface{}) string{
			"alert":    plain,
			"crit":     plain,
			"critical": plain,
			"error":    plain,
			"err":      plain,
			"warn":     plain,
			"warning":  plain,
			"notice":   plain,
			"info":     plain,
			"debug":    plain,
		}
	}

	red := color.New(color.FgRed, color.Bold).SprintfFunc()
	yellow := color.New(color.FgYellow).SprintfFunc()
	white := color.New(color.FgHiWhite).SprintfFunc()
	gray := color.New(color.FgHiBlack).SprintfFunc() // Faint/gray for debug

	return map[string]func(string, ...interface{}) string{
		"alert":    red,
		"crit":     red,
		"critical": red,
		"error":    red,
		"err":      red,
		"warn":     yellow,
		"warning":  yellow,
		"notice":   white,
		"info":     white,
		"debug":    gray,
	}
}

// extractString safely gets a string value from a source map.
func extractString(src map[string]interface{}, key string) string {
	v, ok := src[key]
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// formatTimestamp reformats an RFC3339 timestamp into a compact form.
// Input: "2024-01-15T08:30:00.000Z"
// Output: "2024-01-15 08:30:00"
func formatTimestamp(ts string) string {
	if ts == "" {
		return ts
	}
	// Try to parse and reformat
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		t, err = time.Parse(time.RFC3339, ts)
		if err != nil {
			return ts // Return as-is if unparseable
		}
	}
	return t.UTC().Format("2006-01-02 15:04:05")
}

// isTerminal returns true if stdout is connected to a real terminal.
func isTerminal() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// hasNoColorEnv returns true if the NO_COLOR environment variable is set.
// Per https://no-color.org, any value (including empty string) disables color.
func hasNoColorEnv() bool {
	_, set := os.LookupEnv("NO_COLOR")
	return set
}
