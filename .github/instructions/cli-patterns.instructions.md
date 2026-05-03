---
applyTo: "cmd/**"
---

# CLI Patterns — `cmd/`

> Full reference: [.github/skills/go-cli-patterns.md](../skills/go-cli-patterns.md)

## Core Rule: `cmd/` Contains Only Wiring — No Business Logic

`cmd/root.go` is allowed to:
- Define flags with `rootCmd.Flags().XXXVarP(...)`
- Call `internal/` packages
- Format and print errors

`cmd/root.go` must NOT:
- Build Elasticsearch queries
- Do HTTP calls
- Parse index patterns
- Contain any logic that belongs in `internal/`

## Cobra Command — Required Settings

```go
var rootCmd = &cobra.Command{
    Use:           "kcugrep [flags] [expression]",
    Args:          cobra.ArbitraryArgs,
    RunE:          func(cmd *cobra.Command, args []string) error { return run(args) },
    SilenceUsage:  true,   // REQUIRED — don't dump usage on every error
    SilenceErrors: true,   // REQUIRED — we format our own errors
}
```

Always use `RunE` (not `Run`). `RunE` returns an error instead of calling `os.Exit()`, which enables testing.

## Mutually Exclusive Flags (Use Cobra, Not Manual Checks)

```go
rootCmd.MarkFlagsMutuallyExclusive("url", "env")
rootCmd.MarkFlagsMutuallyExclusive("day", "start-time")
rootCmd.MarkFlagsMutuallyExclusive("day", "end-time")
rootCmd.MarkFlagsMutuallyExclusive("day", "follow")
rootCmd.MarkFlagsMutuallyExclusive("follow", "count")
```

Never check `if flagA != "" && flagB != ""` manually — use `MarkFlagsMutuallyExclusive`.

## Error Handling Pattern

```go
func Execute() error {
    if err := rootCmd.Execute(); err != nil {
        fmt.Fprintf(os.Stderr, "kcugrep: %s\n", err)
        return err
    }
    return nil
}
```

`main.go` calls `os.Exit(1)` only — all error messages are written in `cmd/` to `os.Stderr`.

## Signal Handling (Context Cancellation)

```go
ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer cancel()
// Pass ctx to all internal/ calls
```

Use `signal.NotifyContext` (Go 1.16+). Do NOT use `signal.Notify` with a channel — the context pattern is cleaner.

## Flag Short-Form Compatibility with skygrep

Preserve these short flags exactly for muscle-memory compatibility:

| Flag | Short | Default |
|---|---|---|
| `--start-time` | `-s` | `"30 seconds ago"` |
| `--end-time` | `-e` | `"now"` |
| `--service` | `-S`* | `""` |
| `--host` | `-H` | `""` |
| `--follow` | `-f` | `false` |
| `--env` | `-E` | `"prod"` |
| `--count` | `-c` | `false` |
| `--json` | `-j` | `false` |
