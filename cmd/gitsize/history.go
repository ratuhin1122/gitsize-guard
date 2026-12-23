package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ratuhin1122/gitsize-guard/internal/history"
	"github.com/ratuhin1122/gitsize-guard/internal/shellcmd"
)

const (
	maxHistoryCommits       = 10_000_000
	maxHistoryBudgetSeconds = 24 * 60 * 60
	maxHistoryTop           = 100
)

func runHistory(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", ".", "Repository to scan")
	since := fs.String("since", "", "Report only commits after this revision, or from this date (YYYY-MM-DD or RFC 3339, UTC)")
	maxCommits := fs.Int("max-commits", history.DefaultMaxCommits, "Newest commits to read (or $GITSIZE_HISTORY_MAX_COMMITS)")
	budget := fs.Int("budget-seconds", int(history.DefaultBudget/time.Second), "Time limit in seconds (or $GITSIZE_HISTORY_BUDGET_SECONDS)")
	top := fs.Int("top", history.DefaultTop, "Entries in the top commit and file lists, 1 to 100")
	asJSON := fs.Bool("json", false, "Print JSON instead of text")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	opts, err := resolveHistory(fs, *maxCommits, *budget, *top)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	opts.Dir = shellcmd.NativePath(*repo)
	opts.Since = *since

	report, err := history.Run(opts)
	if err != nil {
		fmt.Fprintf(stderr, "history error: %v\n", err)
		return 2
	}
	write := report.WriteText
	if *asJSON {
		write = report.WriteJSON
	}
	if err := write(stdout); err != nil {
		fmt.Fprintf(stderr, "history error: %v\n", err)
		return 2
	}
	return 0
}

// resolveHistory applies the environment for flags not given explicitly, then
// validates every value, returning all errors together.
func resolveHistory(fs *flag.FlagSet, maxCommits, budget, top int) (history.Options, error) {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	var errs []error
	resolve := func(value int, flagName, envName string, limit int) int {
		name := "--" + flagName
		if v := strings.TrimSpace(os.Getenv(envName)); envName != "" && !set[flagName] && v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s=%q is not a whole number", envName, v))
				return value
			}
			value, name = n, envName
		}
		if value < 1 || value > limit {
			errs = append(errs, fmt.Errorf("%s=%d must be from 1 to %d", name, value, limit))
		}
		return value
	}
	opts := history.Options{
		MaxCommits: resolve(maxCommits, "max-commits", "GITSIZE_HISTORY_MAX_COMMITS", maxHistoryCommits),
		Budget:     time.Duration(resolve(budget, "budget-seconds", "GITSIZE_HISTORY_BUDGET_SECONDS", maxHistoryBudgetSeconds)) * time.Second,
		Top:        resolve(top, "top", "", maxHistoryTop),
	}
	if set["since"] && strings.TrimSpace(fs.Lookup("since").Value.String()) == "" {
		errs = append(errs, errors.New("--since must not be empty"))
	}
	return opts, errors.Join(errs...)
}
