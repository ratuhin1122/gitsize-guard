package history

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestMain isolates the tests from the developer's git setup.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") || strings.HasPrefix(k, "GITSIZE_") {
			os.Unsetenv(k)
		}
	}
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// Setup commands such as git commit start maintenance in the background,
	// whose lock file could come or go while a test checksums .git.
	os.Setenv("GIT_CONFIG_COUNT", "1")
	os.Setenv("GIT_CONFIG_KEY_0", "maintenance.auto")
	os.Setenv("GIT_CONFIG_VALUE_0", "false")
	os.Exit(m.Run())
}

type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := repo{t, t.TempDir()}
	r.git("init", "-q")
	r.git("symbolic-ref", "HEAD", "refs/heads/main")
	r.git("config", "user.name", "Test Author")
	r.git("config", "user.email", "test@example.com")
	r.git("config", "commit.gpgsign", "false")
	return r
}

func (r repo) gitEnv(env []string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r repo) git(args ...string) string { r.t.Helper(); return r.gitEnv(nil, args...) }

// write creates a file of exactly n bytes whose content depends on seed.
func (r repo) write(path string, seed byte, n int) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, bytes.Repeat([]byte{seed}, n), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit records the whole work tree at the given day and returns its id.
func (r repo) commit(day, msg string) string {
	r.t.Helper()
	r.git("add", "-A")
	return r.commitIndex(day, msg)
}

func (r repo) commitIndex(day, msg string) string {
	r.t.Helper()
	at := day + "T12:00:00+00:00"
	r.gitEnv([]string{"GIT_AUTHOR_DATE=" + at, "GIT_COMMITTER_DATE=" + at}, "commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r repo) clone(args ...string) repo {
	r.t.Helper()
	c := repo{r.t, filepath.Join(r.t.TempDir(), "clone")}
	r.git(append(append([]string{"clone", "-q"}, args...), "file://"+slashed(r.dir), c.dir)...)
	return c
}

// slashed makes C:\x into /C:/x, the form file:// URLs need.
func slashed(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func run(t *testing.T, o Options) *Report {
	t.Helper()
	if o.Budget == 0 {
		o.Budget = 2 * time.Minute // loaded CI machines; the default is tested separately
	}
	rep, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func (r repo) checksums() map[string][sha256.Size]byte {
	r.t.Helper()
	sums := map[string][sha256.Size]byte{}
	root := filepath.Join(r.dir, ".git")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			sums[p] = [sha256.Size]byte{}
			return nil
		}
		b, err := os.ReadFile(p)
		sums[p] = sha256.Sum256(b)
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return sums
}

func (r repo) assertUnchanged(before map[string][sha256.Size]byte) {
	r.t.Helper()
	after := r.checksums()
	if len(before) < 5 {
		r.t.Fatalf("only %d .git entries checksummed", len(before))
	}
	if !reflect.DeepEqual(before, after) {
		r.t.Errorf(".git changed: %d entries before, %d after", len(before), len(after))
	}
}

func assertTotals(t *testing.T, rep *Report, commits, blobs int, raw int64) {
	t.Helper()
	got := rep.Totals
	if got.CommitsScanned != commits || got.BlobsCounted != blobs || got.RawBytes != raw {
		t.Errorf("totals = %d commits, %d blobs, %d bytes; want %d, %d, %d",
			got.CommitsScanned, got.BlobsCounted, got.RawBytes, commits, blobs, raw)
	}
}

func hasNote(rep *Report, want string) bool {
	return strings.Contains(strings.Join(rep.Notes, "\n"), want)
}

func TestMonthlyTotalsAndTopLists(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.write("dir/b.bin", 'b', 500)
	c1 := r.commit("2026-01-10", "first")
	r.write("c.bin", 'c', 7000)
	c2 := r.commit("2026-01-20", "add c (#12)")
	r.commitIndex("2026-02-03", "nothing new")
	r.write("a.bin", 'A', 3000)
	c4 := r.commit("2026-04-01", "bigger a")

	rep := run(t, Options{Dir: filepath.Join(r.dir, "dir")}) // a subdirectory still covers everything
	assertTotals(t, rep, 4, 4, 11500)
	if want := []Month{{"2026-01", 8500, 8500}, {"2026-02", 0, 8500}, {"2026-04", 3000, 11500}}; !reflect.DeepEqual(rep.Months, want) {
		t.Errorf("months = %+v, want %+v", rep.Months, want)
	}
	wantCommits := []Commit{
		{c2, "2026-01-20T12:00:00Z", "Test Author", "add c (#12)", 12, 7000, File{"c.bin", 7000, c2}},
		{c4, "2026-04-01T12:00:00Z", "Test Author", "bigger a", 0, 3000, File{"a.bin", 3000, c4}},
		{c1, "2026-01-10T12:00:00Z", "Test Author", "first", 0, 1500, File{"a.bin", 1000, c1}},
	}
	if !reflect.DeepEqual(rep.TopCommits, wantCommits) {
		t.Errorf("top commits = %+v\nwant %+v", rep.TopCommits, wantCommits)
	}
	wantFiles := []File{{"c.bin", 7000, c2}, {"a.bin", 3000, c4}, {"a.bin", 1000, c1}, {"dir/b.bin", 500, c1}}
	if !reflect.DeepEqual(rep.TopFiles, wantFiles) {
		t.Errorf("top files = %+v\nwant %+v", rep.TopFiles, wantFiles)
	}
	if rep.Totals.Truncated || len(rep.Notes) != 0 {
		t.Errorf("unexpected truncation or notes: %+v", rep.Notes)
	}
	if top := run(t, Options{Dir: r.dir, Top: 2}); !reflect.DeepEqual(top.TopFiles, wantFiles[:2]) || len(top.TopCommits) != 2 {
		t.Errorf("Top: 2 gave %+v", top)
	}
}

func TestEachBlobCountsOnce(t *testing.T) {
	r := newRepo(t)
	r.write("z.bin", 'x', 1000)
	r.write("copy.bin", 'x', 1000) // same content, same commit: named by the first path
	c1 := r.commit("2026-01-01", "two copies")
	r.write("later.bin", 'x', 1000)
	r.commit("2026-02-01", "third copy")
	r.git("mv", "z.bin", "renamed.bin")
	r.commitIndex("2026-03-01", "rename")
	r.git("rm", "-q", "copy.bin", "later.bin", "renamed.bin")
	r.commitIndex("2026-04-01", "delete")
	r.write("back.bin", 'x', 1000)
	r.commit("2026-05-01", "bring it back")

	rep := run(t, Options{Dir: r.dir})
	assertTotals(t, rep, 5, 1, 1000)
	if want := []File{{"copy.bin", 1000, c1}}; !reflect.DeepEqual(rep.TopFiles, want) {
		t.Errorf("top files = %+v, want %+v", rep.TopFiles, want)
	}
}

func TestMergeCountsOnlyItsOwnContent(t *testing.T) {
	r := newRepo(t)
	r.write("base.bin", 'b', 100)
	r.commit("2026-01-01", "base")
	r.git("checkout", "-q", "-b", "side")
	r.write("side.bin", 's', 2000)
	side := r.commit("2026-01-02", "side work")
	r.git("checkout", "-q", "main")
	r.write("main.bin", 'm', 300)
	r.commit("2026-01-03", "main work")
	r.git("merge", "-q", "--no-ff", "--no-commit", "side")
	r.write("evil.bin", 'e', 40) // content in neither parent
	merge := r.commit("2026-01-04", "Merge pull request #7 from x/side")

	rep := run(t, Options{Dir: r.dir})
	assertTotals(t, rep, 4, 4, 2440)
	if got := rep.TopCommits[0]; got.Hash != side || got.RawBytes != 2000 {
		t.Errorf("largest commit = %+v, want the side branch's %s", got, side)
	}
	last := rep.TopCommits[len(rep.TopCommits)-1]
	if last.Hash != merge || last.RawBytes != 40 || last.PR != 7 {
		t.Errorf("merge = %+v, want %s with 40 bytes and PR 7", last, merge)
	}
}

// Parents are read first even when a child claims an earlier date.
func TestClockSkew(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	c1 := r.commit("2026-05-01", "parent")
	r.git("mv", "a.bin", "b.bin")
	r.commitIndex("2026-01-01", "child renames, dated earlier")
	rep := run(t, Options{Dir: r.dir})
	if want := []File{{"a.bin", 1000, c1}}; !reflect.DeepEqual(rep.TopFiles, want) {
		t.Errorf("top files = %+v, want %+v", rep.TopFiles, want)
	}
}

func TestLFSPointersAndSubmodules(t *testing.T) {
	r := newRepo(t)
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat("0", 64) + "\nsize 157286400\n"
	if err := os.WriteFile(filepath.Join(r.dir, "model.bin"), []byte(pointer), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",sub")
	r.commitIndex("2026-01-01", "pointer and submodule")
	assertTotals(t, run(t, Options{Dir: r.dir}), 1, 1, int64(len(pointer)))
}

func TestShallowClone(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-01", "a")
	r.write("b.bin", 'b', 200)
	r.commit("2026-02-01", "b")
	r.write("c.bin", 'c', 30)
	r.commit("2026-03-01", "c")
	c := r.clone("--depth", "2")
	before := c.checksums()
	rep := run(t, Options{Dir: c.dir})
	c.assertUnchanged(before)
	assertTotals(t, rep, 2, 3, 1230)
	if !hasNote(rep, "Shallow clone") {
		t.Errorf("notes = %q", rep.Notes)
	}
}

func fetches(t *testing.T, trace string) (calls, fetches int) {
	t.Helper()
	log, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(log), "\n") {
		if strings.Contains(l, "trace: built-in: git") {
			calls++
		}
		if strings.Contains(l, " fetch ") || strings.Contains(l, "upload-pack") {
			fetches++
		}
	}
	return calls, fetches
}

func TestPartialCloneNeverFetches(t *testing.T) {
	r := newRepo(t)
	r.git("config", "uploadpack.allowFilter", "true")
	r.write("old.bin", 'o', 1000)
	r.commit("2026-01-01", "old")
	r.git("rm", "-q", "old.bin")
	r.write("new.bin", 'n', 200)
	r.commit("2026-02-01", "new")

	// The checkout fetches HEAD's blob; the older one stays missing.
	c := r.clone("--filter=blob:none")
	before := c.checksums()
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE", trace)
	rep := run(t, Options{Dir: c.dir})
	t.Setenv("GIT_TRACE", "")

	calls, n := fetches(t, trace)
	t.Logf("%d git calls traced, %d fetches", calls, n)
	if calls == 0 || n != 0 {
		t.Errorf("traced %d git calls and %d fetches; want some calls and no fetch", calls, n)
	}
	c.assertUnchanged(before)
	assertTotals(t, rep, 2, 1, 200)
	if rep.MissingBlobs != 1 || !hasNote(rep, "Skipped 1 blobs") {
		t.Errorf("missing = %d, notes = %q", rep.MissingBlobs, rep.Notes)
	}

	// Control: the trace does show a fetch when git makes one.
	control := filepath.Join(t.TempDir(), "control")
	c.gitEnv([]string{"GIT_TRACE=" + control}, "cat-file", "-s", r.git("rev-parse", "HEAD~1:old.bin"))
	if _, n := fetches(t, control); n == 0 {
		t.Error("control: reading a missing blob traced no fetch, so the check above proves nothing")
	}
}

func TestTreelessCloneIsAnError(t *testing.T) {
	r := newRepo(t)
	r.git("config", "uploadpack.allowFilter", "true")
	r.write("a.bin", 'a', 10)
	r.commit("2026-01-01", "a")
	c := r.clone("--filter=tree:0", "--no-checkout")
	before := c.checksums()
	if _, err := Run(Options{Dir: c.dir}); err == nil || !strings.Contains(err.Error(), "leaves out trees") {
		t.Errorf("err = %v", err)
	}
	c.assertUnchanged(before)
}

func TestBudget(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-01", "a")
	rep := run(t, Options{Dir: r.dir, Budget: time.Nanosecond})
	if !rep.Totals.Truncated || !hasNote(rep, "time budget was reached") {
		t.Errorf("report = %+v", rep)
	}
	assertTotals(t, rep, 0, 0, 0)

	// Wherever the deadline lands, it is a truncation and never an error,
	// and a commit is counted whole or not at all.
	for ms := 10; ms <= 400; ms += 30 {
		rep := run(t, Options{Dir: r.dir, Budget: time.Duration(ms) * time.Millisecond})
		switch got := rep.Totals; {
		case got.CommitsScanned == 1 && got.RawBytes == 1000:
		case got.CommitsScanned == 0 && got.RawBytes == 0 && got.Truncated:
		default:
			t.Errorf("budget %dms: %+v", ms, got)
		}
	}
	if DefaultBudget != 20*time.Second || DefaultMaxCommits != 20000 {
		t.Errorf("defaults changed: %v, %d", DefaultBudget, DefaultMaxCommits)
	}
}

func TestMaxCommits(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-01", "a")
	r.git("mv", "a.bin", "b.bin")
	r.commitIndex("2026-02-01", "rename content older than the window")
	r.write("c.bin", 'c', 50)
	r.commit("2026-03-01", "c")

	rep := run(t, Options{Dir: r.dir, MaxCommits: 2})
	assertTotals(t, rep, 2, 1, 50)
	if !rep.Totals.Truncated || !hasNote(rep, "only the newest 2 commits") {
		t.Errorf("report = %+v", rep)
	}
	if rep := run(t, Options{Dir: r.dir, MaxCommits: 3}); rep.Totals.Truncated {
		t.Errorf("3 of 3 commits read, but truncated: %q", rep.Notes)
	}
}

func TestBlobLimit(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-01", "a")
	r.write("b.bin", 'b', 10)
	r.write("c.bin", 'c', 10)
	r.commit("2026-02-01", "b and c")
	rep := run(t, Options{Dir: r.dir, maxBlobs: 2})
	assertTotals(t, rep, 1, 1, 1000)
	if !rep.Totals.Truncated || !hasNote(rep, "2 distinct blobs") {
		t.Errorf("report = %+v", rep)
	}
}

func TestSince(t *testing.T) {
	r := newRepo(t)
	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-15", "a")
	r.git("rm", "-q", "a.bin")
	r.write("b.bin", 'b', 200)
	c2 := r.commit("2026-02-15", "b replaces a")
	r.write("again.bin", 'a', 1000) // old content returns: not growth
	r.write("c.bin", 'c', 30)
	r.commit("2026-03-15", "c")

	for _, tc := range []struct {
		since          string
		max            int
		commits, blobs int
		raw            int64
		truncated      bool
	}{
		{since: "2026-01-01", commits: 3, blobs: 3, raw: 1230},
		{since: "2026-02-01", commits: 2, blobs: 2, raw: 230},
		{since: "2026-02-15T12:00:00Z", commits: 2, blobs: 2, raw: 230}, // inclusive
		{since: "2026-02-15 12:00:01", commits: 1, blobs: 1, raw: 30},
		{since: "2027-01-01"},
		{since: c2, commits: 1, blobs: 1, raw: 30},
		{since: "HEAD~2", commits: 2, blobs: 2, raw: 230},
		{since: "HEAD"},
		{since: "HEAD~2", max: 3, commits: 2, blobs: 2, raw: 230},
		{since: "HEAD~2", max: 1, commits: 1, blobs: 2, raw: 1030, truncated: true}, // a.bin was never seen
	} {
		t.Run(fmt.Sprintf("%s max %d", tc.since, tc.max), func(t *testing.T) {
			rep := run(t, Options{Dir: r.dir, Since: tc.since, MaxCommits: tc.max})
			assertTotals(t, rep, tc.commits, tc.blobs, tc.raw)
			if rep.Totals.Truncated != tc.truncated {
				t.Errorf("truncated = %v, notes %q", rep.Totals.Truncated, rep.Notes)
			}
		})
	}
	for _, bad := range []string{"yesterday-ish", "2026-13-01", "no-such-branch", "--all"} {
		if _, err := Run(Options{Dir: r.dir, Since: bad}); err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("since %q: err = %v", bad, err)
		}
	}
}

func TestEmptyBareAndMissingRepositories(t *testing.T) {
	r := newRepo(t)
	rep := run(t, Options{Dir: r.dir})
	assertTotals(t, rep, 0, 0, 0)
	if !hasNote(rep, "no commits yet") || rep.Totals.Truncated {
		t.Errorf("empty repository: %+v", rep)
	}

	r.write("a.bin", 'a', 1000)
	r.commit("2026-01-01", "a")
	assertTotals(t, run(t, Options{Dir: r.clone("--bare").dir}), 1, 1, 1000)

	plain := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(plain))
	for _, dir := range []string{plain, filepath.Join(plain, "missing")} {
		if _, err := Run(Options{Dir: dir}); err == nil || !strings.Contains(err.Error(), "not a git repository") {
			t.Errorf("%s: err = %v", dir, err)
		}
	}
}

// The user's git configuration must not change the numbers, and odd names
// must neither confuse the parser nor reach the terminal raw.
func TestHostileConfigAndNames(t *testing.T) {
	r := newRepo(t)
	r.write("dir/a.bin", 'a', 1000)
	if err := os.WriteFile(filepath.Join(r.dir, "order"), []byte("z*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.write("z.bin", 'a', 1000)
	r.git("add", "-A")
	// Windows cannot hold a file with a colon, but a repository can.
	r.git("config", "core.protectNTFS", "false")
	for _, name := range []string{":100644 colon", "0é name"} {
		r.git("update-index", "--add", "--cacheinfo", "100644,"+r.git("rev-parse", ":z.bin")+","+name)
	}
	r.commitIndex("2026-01-01", ":100644 looks like a record \x1b[31mred")
	want := run(t, Options{Dir: r.dir})
	assertTotals(t, want, 1, 2, 1003)

	for _, kv := range [][2]string{{"log.showRoot", "false"}, {"diff.relative", "true"}, {"diff.renames", "copies"},
		{"color.ui", "always"}, {"log.showSignature", "true"}, {"diff.orderFile", "order"}, {"log.date", "relative"},
		{"log.diffMerges", "separate"}, {"core.abbrev", "5"}} {
		r.git("config", kv[0], kv[1])
	}
	got := run(t, Options{Dir: r.dir})
	got.Totals.ScanMS = want.Totals.ScanMS
	if !reflect.DeepEqual(got, want) {
		t.Errorf("configuration changed the report:\n%+v\n%+v", got, want)
	}
	var b bytes.Buffer
	if err := got.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), "?[31mred") || !strings.Contains(b.String(), "0é name") {
		t.Errorf("text output:\n%s", b.String())
	}
}

func TestReadOnlyAndDeterministic(t *testing.T) {
	r := newRepo(t)
	for i := byte(0); i < 6; i++ { // equal sizes: order must come from ties
		r.write(fmt.Sprintf("f%d.bin", 5-i), 'a'+i, 100)
		r.commit("2026-01-01", "same size")
	}
	r.git("gc", "-q")
	r.write("unstaged.bin", 'u', 10)
	before := r.checksums()
	first := run(t, Options{Dir: r.dir})
	r.assertUnchanged(before)
	t.Logf("%d .git entries unchanged", len(before))
	for i := range first.TopCommits[1:] {
		if first.TopCommits[i].Hash >= first.TopCommits[i+1].Hash || first.TopFiles[i].Path >= first.TopFiles[i+1].Path {
			t.Errorf("ties are not ordered by hash and path at %d", i)
		}
	}
	for i := 0; i < 3; i++ {
		again := run(t, Options{Dir: r.dir})
		again.Totals.ScanMS = first.Totals.ScanMS
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs", i)
		}
	}
}

func TestPRNumber(t *testing.T) {
	for subject, want := range map[string]int{
		"Merge pull request #123 from a/b": 123, "Fix (#45)": 45, `Revert "Fix (#45)" (#46)`: 46,
		"See #9": 0, "x Merge pull request #1": 0, "(#99999999999999999999)": 0, "": 0,
	} {
		if got := prNumber(subject); got != want {
			t.Errorf("prNumber(%q) = %d, want %d", subject, got, want)
		}
	}
}
