---
applyTo: "internal/output/**"
---

# Output Formatting — `internal/output/`

> Full reference: [.github/skills/go-cli-patterns.md](../skills/go-cli-patterns.md) — Section 5 (Colored & Formatted Output)

## Severity Color Map

Use `github.com/fatih/color` (already in go.mod):

```go
var severityColors = map[string]*color.Color{
    "alert":  color.New(color.FgRed, color.Bold),
    "crit":   color.New(color.FgRed, color.Bold),
    "err":    color.New(color.FgRed),
    "warn":   color.New(color.FgYellow),
    "notice": color.New(color.FgWhite),
    "info":   color.New(color.FgWhite),
    "debug":  color.New(color.FgHiBlack), // gray
}
```

## Color Auto-Detection — Required

```go
func init() {
    // Disable color when piped or NO_COLOR is set
    if !isatty.IsTerminal(os.Stdout.Fd()) || os.Getenv("NO_COLOR") != "" {
        color.NoColor = true
    }
}
```

Use `github.com/mattn/go-isatty` (already an indirect dep). Respect the `NO_COLOR` environment variable — it's an established convention.

## JSON Output Mode (`--json`)

When `--json` is set, output one JSON object per line (newline-delimited JSON / NDJSON):
```json
{"@timestamp":"2026-03-29T12:34:56Z","severity":"err","service":"wfe","host":"node-01","message":"connection refused"}
```

- No color when in `--json` mode (force `color.NoColor = true`)
- Each line must be a valid, complete JSON object
- Write to `os.Stdout` — errors go to `os.Stderr`

## Default Output Format

```
2026-03-29T12:34:56.000Z  err  wfe  node-01  connection refused
```

Fields: `@timestamp`, `severity`, `service`, `host`, `message`
Column alignment is optional but preferred for readability in terminal mode.

## Missing Fields

Use Go's `text/template` with safe fallbacks. If a field is missing from the ES hit `_source`, render as empty string — never panic on missing keys.

```go
msg, _ := source["message"].(string)    // safe type assertion — empty string if missing
svc, _ := source["service"].(string)
```
