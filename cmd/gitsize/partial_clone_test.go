package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ratuhin1122/gitsize-guard/internal/analyzer"
)

// missingBlobs counts objects reachable from HEAD that are not stored locally.
func missingBlobs(t *testing.T, repo string) int {
	t.Helper()
	out, err := analyzer.RunGitCommand(repo, "rev-list", "--objects", "--missing=print", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "?") {
			n++
		}
	}
	return n
}

// In a blob:none partial clone the hook must not make git fetch missing
// blobs from the promisor remote, even with a near-duplicate candidate in HEAD.
func TestHookPartialCloneDoesNotFetch(t *testing.T) {
	clearThresholdEnv(t)
	t.Setenv("GITSIZE_NEARDUP", "")
	origin := newRepo(t)
	git(t, origin, "config", "uploadpack.allowFilter", "true")
	model := randomBytes(t, 6*mib) // above the 5 MB near-duplicate minimum
	writeFile(t, filepath.Join(origin, "model.bin"), model)
	writeFile(t, filepath.Join(origin, "data.bin"), randomBytes(t, 12*mib))
	git(t, origin, "add", ".")
	git(t, origin, "commit", "-q", "-m", "blobs")

	clone := filepath.Join(t.TempDir(), "clone")
	if _, err := analyzer.RunGitCommand(t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout",
		"file://"+filepath.ToSlash(origin), clone); err != nil {
		t.Fatal(err)
	}
	before := missingBlobs(t, clone)
	if before < 2 {
		t.Fatalf("clone has %d missing blobs; want a partial clone", before)
	}

	near := append([]byte(nil), model...)
	copy(near[len(near)/2:], randomBytes(t, 4096)) // a near-duplicate of HEAD's model.bin
	writeFile(t, filepath.Join(clone, "copy.bin"), near)
	writeFile(t, filepath.Join(clone, "new.bin"), randomBytes(t, 12*mib))

	trace := filepath.Join(t.TempDir(), "trace.txt")
	t.Setenv("GIT_TRACE", trace)
	for _, cmd := range []string{"git add copy.bin", "git add new.bin"} {
		got, reason := hook(t, bash(clone, cmd))
		if got != "deny" {
			t.Errorf("%s: decision %q, want deny (reason: %s)", cmd, got, reason)
		}
		if !strings.Contains(reason, "partial clone") {
			t.Errorf("%s: reason does not explain the skipped near-duplicate check: %s", cmd, reason)
		}
	}
	t.Setenv("GIT_TRACE", "")

	log, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	calls, fetches := 0, 0
	for _, l := range bytes.Split(log, []byte("\n")) {
		if bytes.Contains(l, []byte("trace: built-in: git")) || bytes.Contains(l, []byte("trace: exec: git")) {
			calls++
		}
		if bytes.Contains(l, []byte(" fetch ")) || bytes.Contains(l, []byte("upload-pack")) {
			fetches++
			t.Logf("fetch: %s", l)
		}
	}
	ver, _ := analyzer.RunGitCommand(clone, "version")
	t.Logf("%s: %d git calls traced, %d fetch lines", ver, calls, fetches)
	if calls == 0 {
		t.Fatal("GIT_TRACE recorded no git calls; the trace is not working")
	}
	if fetches != 0 {
		t.Errorf("the hook made git fetch from the promisor remote (%d trace lines)", fetches)
	}
	if after := missingBlobs(t, clone); after != before {
		t.Errorf("missing blobs went from %d to %d: blobs were fetched", before, after)
	}
}
