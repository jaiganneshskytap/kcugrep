package main

import (
	"fmt"
	"os"

	"github.com/kyndryl/kcugrep/cmd"
)

// Build-time variables injected via ldflags
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	cmd.SetVersionInfo(version, commit, date)

	if err := cmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "kcugrep: %s\n", err)
		os.Exit(1)
	}
}
