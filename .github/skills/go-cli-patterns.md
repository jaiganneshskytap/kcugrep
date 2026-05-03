# Skill: Go CLI Tool Patterns & Best Practices

> **Applies to:** kcugrep — building a production-grade CLI in Go  
> **Key Libraries:** cobra (v1.10.2, 43.5k stars, 204k+ dependent projects), fatih/color, lipgloss  
> **Verified against:** https://github.com/spf13/cobra (2026-03-29)  
> **Verified against:** https://cobra.dev/ (2026-03-29)  
> **Last Updated:** 2026-03-29

### Official Source Verification

From cobra.dev and GitHub:
- **Used by:** Kubernetes (kubectl), Docker CLI, GitHub CLI (gh), Hugo, Helm, Istio, Prometheus, Jaeger, Linkerd, Flux — 173,000+ projects worldwide
- **Features confirmed:** Subcommand-based CLIs, POSIX-compliant flags (short & long), nested subcommands, global/local/cascading flags, intelligent suggestions, automatic help generation, auto-generated shell completions (bash, zsh, fish, powershell), auto-generated man pages, Viper integration for 12-factor apps
- **Created by:** Steve Francia (former Go Team member at Google)
- **License:** Apache 2.0

---

## Table of Contents

1. [Project Structure](#1-project-structure)
2. [Cobra Command Framework](#2-cobra-command-framework)
3. [Flag Design & Grouping](#3-flag-design--grouping)
4. [Error Handling Patterns](#4-error-handling-patterns)
5. [Colored & Formatted Output](#5-colored--formatted-output)
6. [Signal Handling](#6-signal-handling)
7. [Cross-Compilation & Distribution](#7-cross-compilation--distribution)
8. [Stdin/Stdout/Stderr Conventions](#8-stdinstdoutstderr-conventions)
9. [Exit Codes](#9-exit-codes)
10. [Testing CLI Tools](#10-testing-cli-tools)

---

## 1. Project Structure

Standard Go CLI project layout (used by kubectl, gh, terraform):

```
kcugrep/
├── main.go                  # Minimal entry point — calls cmd.Execute()
├── cmd/
│   └── root.go              # Root command definition, all flags, Execute()
├── internal/                # Private packages (not importable by others)
│   ├── client/              # Elasticsearch connection & auth
│   ├── query/               # Query building logic
│   ├── search/              # Search, follow, count operations
│   ├── index/               # Index pattern computation
│   └── output/              # Formatting & color
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

### Key Principles

- **`main.go` is minimal** — only calls `cmd.Execute()`. No logic.
- **`internal/`** — Go enforces that `internal` packages can't be imported by external modules. Use this for all business logic.
- **`cmd/`** — Only CLI wiring (flag definitions, arg parsing, calling internal packages). No business logic.
- **No `pkg/` directory** — That pattern is outdated. Use `internal/` for private code.

### main.go Pattern

```go
package main

import (
    "os"
    "github.com/kyndryl/kcugrep/cmd"
)

func main() {
    if err := cmd.Execute(); err != nil {
        os.Exit(1)
    }
}
```

---

## 2. Cobra Command Framework

Cobra is the standard CLI framework (used by kubectl, docker, gh, hugo, terraform).

### Root Command

```go
package cmd

import (
    "fmt"
    "os"
    "github.com/spf13/cobra"
)

var (
    // Flag variables
    environment string
    url         string
    user        string
    password    string
    startTime   string
    endTime     string
    // ... more flags
)

var rootCmd = &cobra.Command{
    Use:   "kcugrep [flags] [expression]",
    Short: "Search nlog from the command line",
    Long: `kcugrep searches nlog Elasticsearch clusters for matching log messages.
    
By default, kcugrep searches prod nlog with a timeframe of 30s ago to now.`,
    Example: `  # Search prod logs from last 30 seconds
  kcugrep "error message"

  # Search test environment, specific service, custom time range
  kcugrep -E test --service wfe -s "3 days ago" -e "1 day ago" "health"

  # Follow logs in real-time
  kcugrep -s "10 minutes ago" --follow "GET"`,
    Args: cobra.ArbitraryArgs,
    RunE: func(cmd *cobra.Command, args []string) error {
        // Main execution logic
        return run(args)
    },
    SilenceUsage:  true, // Don't print usage on errors
    SilenceErrors: true, // We handle error printing ourselves
}

func Execute() error {
    return rootCmd.Execute()
}

func init() {
    // Register flags in init()
    rootCmd.Flags().StringVarP(&environment, "environment", "E", "prod", "Environment to search (prod, test, integ)")
    rootCmd.Flags().StringVarP(&url, "url", "U", "", "Custom Elasticsearch URL")
    // ... more flags
}
```

### Key Cobra Features

| Feature | Usage |
|---|---|
| `RunE` (not `Run`) | Returns errors instead of calling `os.Exit()` — enables testing |
| `SilenceUsage: true` | Don't dump usage text on every error |
| `SilenceErrors: true` | We format our own error messages |
| `Args: cobra.ArbitraryArgs` | Accept 0+ positional args (the search expression) |
| `Example` field | Shown in `--help` — use realistic examples |

---

## 3. Flag Design & Grouping

### Flag Types

```go
// String flag with short form
rootCmd.Flags().StringVarP(&startTime, "start-time", "s", "30 seconds ago", "Start of time range")

// Bool flag
rootCmd.Flags().BoolVarP(&follow, "follow", "f", false, "Follow mode (like tail -f)")

// Int flag
rootCmd.Flags().IntVar(&resultSize, "result-size", 10000, "Max results to return")

// String with choices (validated in RunE, not by cobra)
rootCmd.Flags().StringVarP(&severity, "severity", "S", "", "Filter by severity (alert, crit, err, warn, notice, info, debug)")
```

### Flag Groups (Cobra v1.8+)

```go
// Mark flags as mutually exclusive
rootCmd.MarkFlagsMutuallyExclusive("url", "environment")
rootCmd.MarkFlagsMutuallyExclusive("day", "start-time")
rootCmd.MarkFlagsMutuallyExclusive("day", "end-time")
rootCmd.MarkFlagsMutuallyExclusive("day", "follow")
rootCmd.MarkFlagsMutuallyExclusive("index-pattern", "errors-index")
```

This replaces skygrep's manual conflict checking with declarative constraints.

### Flag Naming Conventions

| Convention | Example | Notes |
|---|---|---|
| Lowercase kebab-case | `--start-time` | Standard for Go CLI tools |
| Single-char short form | `-s` | For frequently used flags |
| No short form for rare flags | `--result-size` | Avoids collisions |
| Verb flags are bool | `--follow`, `--count` | Action toggles |
| `--no-` prefix for disabling | `--no-separator` | Standard negation pattern |

### Flag Compatibility with skygrep

Preserve the same short flags so existing users' muscle memory works:

| Flag | skygrep | kcugrep | Notes |
|---|---|---|---|
| `-E` | `--environment` | `--environment` | Same |
| `-U` | `--url` | `--url` | Same |
| `-s` | `--start-time` | `--start-time` | Same |
| `-e` | `--end-time` | `--end-time` | Same |
| `-Y` | `--service` | `--service` | Same |
| `-H` | `--host` | `--host` | Same |
| `-C` | `--context-string` | `--context-string` | Same |
| `-S` | `--severity` | `--severity` | Same |
| `-R` | `--region` | `--region` | Same |
| `-A` | `--advanced` | `--advanced` | Same |
| `-V` | `--verbatim-output` | `--json` | Rename for clarity |
| `-N` | `--no-separator` | `--no-separator` | Same |
| `-f` | `--follow` | `--follow` | Same |
| `-c` | `--count` | `--count` | Same |
| `-d` | `--day` | `--day` | Same |
| (new) | — | `--tls-skip-verify` | Opt-in TLS skip |
| (new) | — | `--parallel` | Enable parallel time-slicing |

---

## 4. Error Handling Patterns

### Wrap Errors with Context

```go
import "fmt"

func connectToES(url string) (*elasticsearch.Client, error) {
    cfg := elasticsearch.Config{Addresses: []string{url}}
    client, err := elasticsearch.NewClient(cfg)
    if err != nil {
        return nil, fmt.Errorf("connecting to elasticsearch at %s: %w", url, err)
    }
    return client, nil
}
```

### User-Facing Error Messages

```go
func run(args []string) error {
    client, err := connectToES(url)
    if err != nil {
        // Check for specific error types
        if isConnectionRefused(err) {
            return fmt.Errorf("cannot connect to %s — are you on VPN?", url)
        }
        if isAuthError(err) {
            return fmt.Errorf("authentication failed — use -u/--user to provide credentials")
        }
        return err
    }
    // ...
}
```

### Top-Level Error Printing

```go
func main() {
    if err := cmd.Execute(); err != nil {
        fmt.Fprintf(os.Stderr, "kcugrep: %s\n", err)
        os.Exit(1)
    }
}
```

### Never Panic in CLI Tools

- Use `error` returns, never `panic()` or `log.Fatal()`.
- `log.Fatal()` calls `os.Exit(1)` without running deferred functions.

---

## 5. Colored & Formatted Output

### fatih/color (Simple, Cross-Platform)

```go
import "github.com/fatih/color"

// Predefined colors
var (
    colorRed    = color.New(color.FgRed, color.Bold)
    colorYellow = color.New(color.FgYellow)
    colorGreen  = color.New(color.FgGreen)
    colorGray   = color.New(color.FgHiBlack)
    colorWhite  = color.New(color.FgWhite)
)

// Severity-based coloring
func colorForSeverity(severity string) *color.Color {
    switch severity {
    case "alert", "crit":
        return colorRed
    case "err":
        return color.New(color.FgRed)
    case "warn":
        return colorYellow
    case "notice", "info":
        return colorWhite
    case "debug":
        return colorGray
    default:
        return colorWhite
    }
}

// Usage
func printLogLine(severity, line string) {
    c := colorForSeverity(severity)
    c.Println(line)
}
```

### Respect NO_COLOR and Pipe Detection

```go
import (
    "os"
    "github.com/fatih/color"
    "golang.org/x/term"
)

func init() {
    // fatih/color automatically respects NO_COLOR env var
    // Also disable color when stdout is not a terminal (piping)
    if !term.IsTerminal(int(os.Stdout.Fd())) {
        color.NoColor = true
    }
}
```

This is important: `kcugrep ... | grep foo` should NOT emit ANSI codes.

### Stderr Messages (Warnings, Progress)

```go
func printWarning(format string, args ...interface{}) {
    msg := fmt.Sprintf(format, args...)
    fmt.Fprintf(os.Stderr, "%s %s\n", color.YellowString("warning:"), msg)
}

func printError(format string, args ...interface{}) {
    msg := fmt.Sprintf(format, args...)
    fmt.Fprintf(os.Stderr, "%s %s\n", color.RedString("error:"), msg)
}
```

---

## 6. Signal Handling

### Graceful Shutdown

```go
import (
    "context"
    "os"
    "os/signal"
    "syscall"
)

func run(args []string) error {
    // Create cancellable context
    ctx, cancel := context.WithCancel(context.Background())
    defer cancel()

    // Listen for interrupt signals
    sigCh := make(chan os.Signal, 1)
    signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

    go func() {
        <-sigCh
        cancel() // Cancel context → all operations using ctx will stop
    }()

    // Pass ctx to all operations
    return search(ctx, client, query)
}
```

### Handling SIGPIPE (Broken Pipe)

When output is piped to `head` or `grep`, SIGPIPE occurs when the pipe closes. Handle it gracefully:

```go
// In main.go or init
import "golang.org/x/sys/unix"

func init() {
    // Reset SIGPIPE to default behavior (terminate silently)
    signal.Reset(syscall.SIGPIPE)
}
```

This avoids the need for the Python `signal(SIGPIPE, SIG_DFL)` workaround, and is cross-platform safe (Windows doesn't have SIGPIPE, and this code simply won't run there).

---

## 7. Cross-Compilation & Distribution

### Go's Native Cross-Compilation

```bash
# macOS ARM (Apple Silicon)
GOOS=darwin GOARCH=arm64 go build -o kcugrep-darwin-arm64

# macOS Intel
GOOS=darwin GOARCH=amd64 go build -o kcugrep-darwin-amd64

# Linux
GOOS=linux GOARCH=amd64 go build -o kcugrep-linux-amd64

# Windows
GOOS=windows GOARCH=amd64 go build -o kcugrep-windows-amd64.exe
```

### Build Flags for Production

```bash
go build -ldflags="-s -w -X main.version=1.0.0 -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o kcugrep
```

| Flag | Purpose |
|---|---|
| `-s` | Strip symbol table (smaller binary) |
| `-w` | Strip DWARF debug info (smaller binary) |
| `-X main.version=` | Inject version at build time |
| `-X main.commit=` | Inject git commit hash |
| `-X main.date=` | Inject build date |

### Version Info in Code

```go
// main.go or cmd/version.go
var (
    version = "dev"
    commit  = "none"
    date    = "unknown"
)

// In cobra command
rootCmd.Version = fmt.Sprintf("%s (commit: %s, built: %s)", version, commit, date)
```

### Makefile

```makefile
VERSION ?= $(shell git describe --tags --always --dirty)
COMMIT  ?= $(shell git rev-parse --short HEAD)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -ldflags="-s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)"

.PHONY: build build-all clean test lint

build:
	go build $(LDFLAGS) -o kcugrep .

build-all:
	GOOS=darwin  GOARCH=arm64 go build $(LDFLAGS) -o dist/kcugrep-darwin-arm64 .
	GOOS=darwin  GOARCH=amd64 go build $(LDFLAGS) -o dist/kcugrep-darwin-amd64 .
	GOOS=linux   GOARCH=amd64 go build $(LDFLAGS) -o dist/kcugrep-linux-amd64 .
	GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o dist/kcugrep-windows-amd64.exe .

clean:
	rm -rf kcugrep dist/

test:
	go test ./... -v -race

lint:
	golangci-lint run ./...
```

---

## 8. Stdin/Stdout/Stderr Conventions

| Stream | Purpose in kcugrep |
|---|---|
| `stdout` | Log results only (machine-parseable when piped) |
| `stderr` | Warnings, errors, progress info, "max results" notice |
| `stdin` | Not used (but reserve for future pipe input) |

### Why This Matters

```bash
# This should work cleanly — only log lines go to the file
kcugrep -s "1 hour ago" "error" > errors.log

# Warnings still visible on screen (stderr)
kcugrep -s "1 hour ago" "error" > errors.log
# stderr: "warning: returned maximum 10000 results, use --result-size to increase"

# Piping works
kcugrep -s "1 hour ago" "error" | grep "timeout" | wc -l
```

---

## 9. Exit Codes

| Code | Meaning |
|---|---|
| `0` | Success — results found |
| `1` | No results found (matches `grep` behavior) |
| `2` | Usage error (bad flags, invalid arguments) |
| `3` | Connection error (can't reach ES) |
| `4` | Authentication error |
| `5` | Query error (bad Lucene syntax) |

This matches the `grep` convention where exit code 1 = no matches.

---

## 10. Testing CLI Tools

### Table-Driven Tests (Standard Go Pattern)

```go
func TestQueryBuilder(t *testing.T) {
    tests := []struct {
        name       string
        expression string
        service    string
        host       string
        severity   string
        wantQuery  string
    }{
        {
            name:       "simple expression",
            expression: "error",
            wantQuery:  `"error"`,
        },
        {
            name:       "expression with service",
            expression: "error",
            service:    "wfe",
            wantQuery:  `"error"`, // service is now a term filter, not in query_string
        },
        {
            name:       "advanced mode",
            expression: "error AND timeout",
            wantQuery:  "error AND timeout",
        },
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            q := BuildQuery(tt.expression, tt.service, tt.host, tt.severity, false)
            if q != tt.wantQuery {
                t.Errorf("got %q, want %q", q, tt.wantQuery)
            }
        })
    }
}
```

### Integration Tests with Test Containers (Optional)

For testing against real ES:
```go
// Use testcontainers-go to spin up an ES container
// Only for integration tests, not unit tests
```

### Testing cobra Commands

```go
func TestRootCommand(t *testing.T) {
    cmd := rootCmd
    buf := new(bytes.Buffer)
    cmd.SetOut(buf)
    cmd.SetArgs([]string{"--help"})
    err := cmd.Execute()
    if err != nil {
        t.Fatal(err)
    }
    if !strings.Contains(buf.String(), "kcugrep") {
        t.Error("help output doesn't contain tool name")
    }
}
```
