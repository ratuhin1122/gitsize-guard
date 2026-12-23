// Package history reports how a repository's stored content grew over time:
// the raw (uncompressed) bytes of every blob, charged to the first commit
// that introduced it. It only reads: no git object, ref, index or config is
// written, and nothing is ever fetched.
package history

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ratuhin1122/gitsize-guard/internal/analyzer"
)

// Production defaults.
const (
	DefaultMaxCommits = 20000
	DefaultTop        = 10
	DefaultBudget     = 20 * time.Second

	// defaultMaxBlobs bounds the set of blob ids kept to count each once.
	defaultMaxBlobs = 1_000_000
)

// Options selects what to scan. Nonpositive limits use the defaults.
type Options struct {
	Dir        string // any directory of the repository
	Since      string // report only commits after this revision or date; empty for all
	MaxCommits int    // newest commits to read
	Top        int    // entries in each top list
	Budget     time.Duration

	maxBlobs int // tests only
}

// Report is the result of a scan. All sizes are raw (uncompressed) bytes.
type Report struct {
	Metric       string   `json:"metric"`
	Totals       Totals   `json:"totals"`
	Months       []Month  `json:"months"`
	TopCommits   []Commit `json:"top_commits"`
	TopFiles     []File   `json:"top_files"`
	MissingBlobs int      `json:"missing_blobs"` // not stored locally, so not counted
	Notes        []string `json:"notes"`
}

// Totals covers the reported commits.
type Totals struct {
	CommitsScanned int   `json:"commits_scanned"`
	BlobsCounted   int   `json:"blobs_counted"`
	RawBytes       int64 `json:"raw_bytes"`
	ScanMS         int64 `json:"scan_ms"`
	Truncated      bool  `json:"truncated"`
}

// Month is the growth of one calendar month (committer date, UTC).
type Month struct {
	Month              string `json:"month"` // YYYY-MM
	RawBytes           int64  `json:"raw_bytes"`
	CumulativeRawBytes int64  `json:"cumulative_raw_bytes"`
}

// Commit is one commit that introduced content.
type Commit struct {
	Hash        string `json:"hash"`
	Date        string `json:"date"` // committer date, RFC 3339 in UTC
	Author      string `json:"author"`
	Subject     string `json:"subject"`
	PR          int    `json:"pr,omitempty"`
	RawBytes    int64  `json:"raw_bytes"`
	LargestFile File   `json:"largest_file"`
}

// File is a blob, named by its path in the commit that introduced it.
type File struct {
	Path     string `json:"path"`
	RawBytes int64  `json:"raw_bytes"`
	Commit   string `json:"commit"`
}

// oid holds a SHA-1 or SHA-256 object id compactly.
type oid [32]byte

func parseOID(s string) (id oid, err error) {
	if len(s) > 2*len(id) {
		return id, fmt.Errorf("bad object id %q", s)
	}
	_, err = hex.Decode(id[:], []byte(s))
	return id, err
}

var errTooManyBlobs = errors.New("blob limit reached")

type scan struct {
	ctx    context.Context
	dir    string
	opts   Options
	seen   map[oid]struct{} // blobs already charged to a commit
	months map[string]int64
	sizes  sizer
	since  time.Time // zero unless Options.Since is a date
	rep    *Report
}

// Run scans the history of HEAD, oldest commit first. Reaching a limit is not
// an error: the report is marked truncated and says why.
func Run(opts Options) (*Report, error) {
	if opts.MaxCommits <= 0 {
		opts.MaxCommits = DefaultMaxCommits
	}
	if opts.Top <= 0 {
		opts.Top = DefaultTop
	}
	if opts.Budget <= 0 {
		opts.Budget = DefaultBudget
	}
	if opts.maxBlobs <= 0 {
		opts.maxBlobs = defaultMaxBlobs
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), opts.Budget)
	defer cancel()

	s := &scan{
		ctx: ctx, dir: opts.Dir, opts: opts,
		seen:   map[oid]struct{}{},
		months: map[string]int64{},
		rep: &Report{
			Metric: "raw (uncompressed) blob bytes",
			Months: []Month{}, TopCommits: []Commit{}, TopFiles: []File{}, Notes: []string{},
		},
	}
	if err := s.run(); err != nil {
		return nil, err
	}
	s.finish()
	s.rep.Totals.ScanMS = time.Since(start).Milliseconds()
	return s.rep, nil
}

func (s *scan) run() error {
	// These lookups are quick and independent of the repository's size, so
	// they run outside the budget: an expired budget must not be mistaken
	// for "not a repository" or an invalid --since.
	setup := context.Background()
	if _, err := s.git(setup, "rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("%s is not a git repository, or git cannot read it: %w", s.dir, err)
	}
	sinceRev, err := s.resolveSince(setup)
	if err != nil {
		return err
	}
	if _, err := s.git(setup, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		if s.unborn(setup) {
			s.note("The repository has no commits yet, so there is no history to report.")
			return nil
		}
		return fmt.Errorf("cannot read HEAD: %w", err)
	}
	shallow, err := s.git(setup, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return err
	}
	if shallow == "true" {
		s.note("Shallow clone: older history is not available, so everything the oldest commits contained is counted as added by them.")
	}
	partial, err := s.partialClone(setup)
	if err != nil {
		return err
	}
	if partial {
		s.sizes = &localSizer{scan: s}
	} else {
		s.sizes = &batchSizer{scan: s}
	}
	defer s.sizes.close()

	return s.limits(s.walkAll(sinceRev))
}

// limits turns reaching a limit into a truncated report.
func (s *scan) limits(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errTooManyBlobs):
		s.truncated(fmt.Sprintf("the limit of %d distinct blobs was reached", s.opts.maxBlobs))
	case s.ctx.Err() != nil:
		s.truncated(fmt.Sprintf("the %s time budget was reached", s.opts.Budget))
	default:
		return err
	}
	return nil
}

func (s *scan) truncated(why string) {
	s.rep.Totals.Truncated = true
	s.note(fmt.Sprintf("Truncated: %s after %d reported commits. Commits are read oldest first, so newer ones are missing.",
		why, s.rep.Totals.CommitsScanned))
}

func (s *scan) walkAll(sinceRev string) error {
	limit := s.opts.MaxCommits
	if sinceRev == "" {
		return s.walkNewest("HEAD", limit, true)
	}
	// Commits to report use the allowance first, but the older ones are read
	// before them: they show which blobs already existed.
	reported := sinceRev + "..HEAD"
	n, err := s.count(reported, limit)
	if err != nil {
		return err
	}
	if err := s.walkNewest(sinceRev, limit-n, false); err != nil {
		return err
	}
	return s.walkNewest(reported, limit, true)
}

// walkNewest walks the newest commits of revs, at most limit.
func (s *scan) walkNewest(revs string, limit int, report bool) error {
	n, err := s.count(revs, limit+1)
	if err != nil {
		return err
	}
	if n > limit {
		n = limit
		if !s.rep.Totals.Truncated {
			s.rep.Totals.Truncated = true
			s.note(fmt.Sprintf("Truncated: only the newest %d commits were read (--max-commits). Older commits are not included, and content they had counts as new if a commit that was read brings it back.", s.opts.MaxCommits))
		}
	}
	if n == 0 {
		return nil
	}
	return s.walk(revs, n, report)
}

// count returns the number of commits in revs, at most limit.
func (s *scan) count(revs string, limit int) (int, error) {
	out, err := s.git(s.ctx, "rev-list", "--count", "--max-count="+strconv.Itoa(limit), revs, "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// change is one blob a commit points a path at.
type change struct {
	path string
	hash string
	id   oid
}

// walk reads the newest n commits of revs, oldest first, and records them.
//
// Parents always come before children (--topo-order), whatever the commit
// dates say. For a merge, -c lists only paths that differ from every parent,
// so content merged from a branch stays charged to the branch's commits while
// content added by the merge itself is not lost. The options after that pin
// down the output against the user's git configuration.
func (s *scan) walk(revs string, n int, report bool) error {
	p, err := s.start(false, "log", "-z", "--topo-order", "--reverse", "--max-count="+strconv.Itoa(n),
		"--root", "-c", "--raw", "--no-abbrev", "--no-renames",
		"--no-relative", "--no-color", "--no-ext-diff", "--no-show-signature", "--no-mailmap", "--encoding=UTF-8",
		"--format=tformat:%H%x00%ct%x00%an%x00%s", revs, "--")
	if err != nil {
		return err
	}
	defer p.stop()
	return s.parse(p, report)
}

// parse reads git log's NUL-separated output. A commit is four header fields,
// then for each changed path a ":<modes> <ids> <status>" field and the path.
func (s *scan) parse(p *process, report bool) error {
	var cur *Commit
	var when time.Time
	var added []change
	var old []oid
	flush := func() error {
		if cur == nil {
			return nil
		}
		return s.record(cur, when, added, old, report)
	}
	for {
		field, ok, err := p.field()
		if err != nil {
			return err
		}
		if !ok {
			// A killed git also ends its output: check before trusting that
			// the last commit is complete.
			if err := p.wait(); err != nil {
				return err
			}
			return flush()
		}
		field = strings.TrimPrefix(field, "\n")
		if field == "" {
			continue // git separates a merge's header from its paths
		}
		if !strings.HasPrefix(field, ":") {
			if err := flush(); err != nil {
				return err
			}
			var rest [3]string
			for i := range rest {
				if rest[i], ok, err = p.field(); err != nil {
					return err
				} else if !ok {
					return p.unexpected("a cut-off commit header")
				}
			}
			ct, err := strconv.ParseInt(rest[0], 10, 64)
			if err != nil {
				return p.unexpected(fmt.Sprintf("commit date %q", rest[0]))
			}
			when = time.Unix(ct, 0).UTC()
			cur = &Commit{Hash: field, Date: when.Format(time.RFC3339), Author: rest[1], Subject: rest[2]}
			added, old = added[:0], old[:0]
			continue
		}

		path, ok, err := p.field()
		if err != nil {
			return err
		}
		meta := strings.TrimLeft(field, ":")
		parents := len(field) - len(meta)
		f := strings.Fields(meta)
		// <old mode>... <new mode> <old id>... <new id> <status>
		if !ok || cur == nil || len(f) != 2*(parents+1)+1 {
			return p.unexpected(fmt.Sprintf("record %q", field))
		}
		for i := 0; i <= parents; i++ {
			mode, hash := f[i], f[parents+1+i]
			if mode == "000000" || mode == "160000" { // no file; a submodule
				continue
			}
			id, err := parseOID(hash)
			if err != nil {
				return p.unexpected(err.Error())
			}
			if _, dup := s.seen[id]; dup {
				continue
			}
			if i < parents {
				old = append(old, id)
			} else {
				added = append(added, change{path: path, hash: hash, id: id})
			}
		}
		if len(s.seen)+len(added)+len(old) > s.opts.maxBlobs {
			return errTooManyBlobs
		}
	}
}

// record charges the blobs c introduces to it.
func (s *scan) record(c *Commit, when time.Time, added []change, old []oid, report bool) error {
	// Content a commit replaces or deletes existed before it. That matters
	// only when older commits were not read: a rename still adds nothing.
	for _, id := range old {
		s.seen[id] = struct{}{}
	}
	// Name a blob added at several paths by the first, whatever diff.orderFile says.
	sort.Slice(added, func(i, j int) bool { return added[i].path < added[j].path })
	fresh := added[:0]
	for _, a := range added {
		if _, dup := s.seen[a.id]; !dup {
			s.seen[a.id] = struct{}{}
			fresh = append(fresh, a)
		}
	}
	if !report || when.Before(s.since) {
		return nil
	}

	sizes, err := s.sizes.sizes(fresh)
	if err != nil {
		return err
	}
	for i, a := range fresh {
		n := sizes[i]
		if n < 0 {
			s.rep.MissingBlobs++
			continue
		}
		f := File{Path: a.path, RawBytes: n, Commit: c.Hash}
		s.rep.Totals.BlobsCounted++
		c.RawBytes += n
		if c.LargestFile.Path == "" || fileLess(f, c.LargestFile) {
			c.LargestFile = f
		}
		s.rep.TopFiles = insertTop(s.rep.TopFiles, f, s.opts.Top, fileLess)
	}
	s.rep.Totals.CommitsScanned++
	s.rep.Totals.RawBytes += c.RawBytes
	s.months[when.Format("2006-01")] += c.RawBytes
	if c.RawBytes > 0 {
		c.PR = prNumber(c.Subject)
		s.rep.TopCommits = insertTop(s.rep.TopCommits, *c, s.opts.Top, commitLess)
	}
	return nil
}

// finish fills in the parts of the report derived from the whole scan.
func (s *scan) finish() {
	for m, n := range s.months {
		s.rep.Months = append(s.rep.Months, Month{Month: m, RawBytes: n})
	}
	sort.Slice(s.rep.Months, func(i, j int) bool { return s.rep.Months[i].Month < s.rep.Months[j].Month })
	var sum int64
	for i := range s.rep.Months {
		sum += s.rep.Months[i].RawBytes
		s.rep.Months[i].CumulativeRawBytes = sum
	}
	if n := s.rep.MissingBlobs; n > 0 {
		s.note(fmt.Sprintf("Skipped %d blobs that are not stored locally, as in a partial clone: their sizes are unknown and were not fetched, so the totals are too low.", n))
	}
}

func (s *scan) note(n string) { s.rep.Notes = append(s.rep.Notes, n) }

func fileLess(a, b File) bool {
	if a.RawBytes != b.RawBytes {
		return a.RawBytes > b.RawBytes
	}
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	return a.Commit < b.Commit
}

func commitLess(a, b Commit) bool {
	if a.RawBytes != b.RawBytes {
		return a.RawBytes > b.RawBytes
	}
	return a.Hash < b.Hash
}

// insertTop inserts v into the sorted list, keeping at most k entries.
func insertTop[T any](list []T, v T, k int, less func(a, b T) bool) []T {
	i := sort.Search(len(list), func(i int) bool { return less(v, list[i]) })
	if i >= k {
		return list
	}
	list = slices.Insert(list, i, v)
	return list[:min(len(list), k)]
}

var (
	mergePR  = regexp.MustCompile(`^Merge pull request #(\d+)\b`)
	squashPR = regexp.MustCompile(`\(#(\d+)\)`)
)

// prNumber extracts a pull request number from a commit subject, or 0. The
// last "(#n)" wins: reverting a squashed PR quotes the original one first.
func prNumber(subject string) int {
	m := mergePR.FindStringSubmatch(subject)
	if m == nil {
		if all := squashPR.FindAllStringSubmatch(subject, -1); all != nil {
			m = all[len(all)-1]
		}
	}
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0 // too large to be one
	}
	return n
}

// resolveSince interprets Options.Since as a revision, or failing that as a
// date, which sets s.since. Git's own date parser is not used: it silently
// reads anything it does not understand as the current time.
func (s *scan) resolveSince(ctx context.Context) (rev string, err error) {
	v := strings.TrimSpace(s.opts.Since)
	if v == "" {
		return "", nil
	}
	if !strings.HasPrefix(v, "-") {
		if rev, err := s.git(ctx, "rev-parse", "--verify", "--quiet", v+"^{commit}"); err == nil {
			return rev, nil
		}
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			s.since = t
			return "", nil
		}
	}
	return "", fmt.Errorf("--since=%q is neither a commit in this repository nor a date such as 2026-01-31 or 2026-01-31T15:04:05Z", v)
}

// unborn reports whether HEAD names a branch that has no commits yet.
func (s *scan) unborn(ctx context.Context) bool {
	ref, err := s.git(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return false
	}
	_, err = s.git(ctx, "show-ref", "--verify", "--quiet", ref)
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

// partialClone reports whether objects may be missing locally because the
// repository is a partial clone. One without trees cannot be scanned.
func (s *scan) partialClone(ctx context.Context) (bool, error) {
	out, err := s.git(ctx, "config", "--get-regexp", `^(extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, nil // no such keys
		}
		return false, err
	}
	partial := false
	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(line, " ")
		val = strings.ToLower(strings.TrimSpace(val))
		if strings.HasSuffix(key, ".partialclonefilter") && (strings.Contains(val, "tree:") || strings.Contains(val, "tree%3a")) {
			return true, fmt.Errorf("this partial clone leaves out trees (filter %s), which history needs and will not fetch: use a full or blob:none clone", val)
		}
		partial = partial || !strings.HasSuffix(key, ".promisor") || val == "true"
	}
	return partial, nil
}

// git runs a short git command and returns its trimmed output.
func (s *scan) git(ctx context.Context, args ...string) (string, error) {
	cmd := command(ctx, s.dir, args...)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := analyzer.GitCommand(ctx, dir, args...)
	// How long to wait for the last output of a git that has exited. The
	// hook's shorter wait can fail a successful call on a busy machine.
	cmd.WaitDelay = 2 * time.Second
	// Some git versions (2.44 for one) ignore GIT_NO_LAZY_FETCH. Allowing no
	// transport makes a fetch impossible even where one is not foreseen.
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=none")
	return cmd
}
