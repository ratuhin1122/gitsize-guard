package history

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/ratuhin1122/gitsize-guard/internal/analyzer"
)

// WriteJSON writes the report as indented JSON.
func (r *Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

// WriteText writes the report for people to read.
func (r *Report) WriteText(w io.Writer) error {
	var b strings.Builder
	size := analyzer.HumanReadableSize
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	p("Repository growth: raw (uncompressed) blob bytes, counted at the first commit that adds them")
	p("")
	p("Totals")
	p("  commits scanned  %d", r.Totals.CommitsScanned)
	p("  blobs counted    %d", r.Totals.BlobsCounted)
	p("  raw bytes added  %d (%s)", r.Totals.RawBytes, size(r.Totals.RawBytes))
	p("  scan time        %.2fs", float64(r.Totals.ScanMS)/1000)
	truncated := "no"
	if r.Totals.Truncated {
		truncated = "yes (see notes)"
	}
	p("  truncated        %s", truncated)

	if len(r.Months) > 0 {
		p("")
		p("Growth by month (commit date, UTC)")
		p("  %-7s  %12s  %12s", "month", "raw added", "cumulative")
		for _, m := range r.Months {
			p("  %-7s  %12s  %12s", m.Month, size(m.RawBytes), size(m.CumulativeRawBytes))
		}
	}
	if len(r.TopCommits) > 0 {
		p("")
		p("Top commits by raw bytes added")
		for _, c := range r.TopCommits {
			pr := ""
			if c.PR > 0 {
				pr = fmt.Sprintf("  [PR #%d]", c.PR)
			}
			p("  %10s  %s  %s  %s  %s%s", size(c.RawBytes), short(c.Hash), c.Date[:len(c.Date)-len("T00:00:00Z")], printable(c.Author), printable(c.Subject), pr)
			p("  %10s  largest: %s (%s)", "", printable(c.LargestFile.Path), size(c.LargestFile.RawBytes))
		}
	}
	if len(r.TopFiles) > 0 {
		p("")
		p("Top files by raw size (path when first added)")
		for _, f := range r.TopFiles {
			p("  %10s  %s  %s", size(f.RawBytes), short(f.Commit), printable(f.Path))
		}
	}
	if len(r.Notes) > 0 {
		p("")
		p("Notes")
		for _, n := range r.Notes {
			p("  - %s", n)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// short abbreviates a commit id to a fixed length, so output does not depend
// on core.abbrev or on what else the repository holds.
func short(hash string) string { return hash[:min(len(hash), 12)] }

// printable replaces control characters, which commit metadata and paths may
// contain and a terminal would act on.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}
