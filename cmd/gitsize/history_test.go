package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ratuhin1122/gitsize-guard/internal/history"
)

func runHistoryArgs(args ...string) (stdout, stderr string, code int) {
	var o, e bytes.Buffer
	code = run(append([]string{"history"}, args...), strings.NewReader(""), &o, &e)
	return o.String(), e.String(), code
}

func TestHistoryJSONMatchesText(t *testing.T) {
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.bin"), randomBytes(t, 3000))
	writeFile(t, filepath.Join(repo, "b.bin"), randomBytes(t, 70000))
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "two <files> (#5)")

	js, errOut, code := runHistoryArgs("--repo", repo, "--json", "--budget-seconds", "120")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	var rep history.Report
	if err := json.Unmarshal([]byte(js), &rep); err != nil {
		t.Fatalf("%v\n%s", err, js)
	}
	if len(rep.TopCommits) == 0 || rep.TopCommits[0].PR != 5 || len(rep.Months) == 0 || rep.Totals.RawBytes < 73000 {
		t.Fatalf("report = %+v", rep)
	}
	if !strings.Contains(js, "raw (uncompressed) blob bytes") {
		t.Errorf("JSON does not name the metric:\n%s", js)
	}

	text, errOut, code := runHistoryArgs("--repo", repo, "--budget-seconds", "120")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		fmt.Sprintf("commits scanned  %d\n", rep.Totals.CommitsScanned),
		fmt.Sprintf("blobs counted    %d\n", rep.Totals.BlobsCounted),
		fmt.Sprintf("raw bytes added  %d (", rep.Totals.RawBytes),
		"truncated        no\n", rep.Months[0].Month, "b.bin", "[PR #5]", "two <files>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
}

func TestHistoryInvalidValues(t *testing.T) {
	repo := newRepo(t)
	const commits, budget = "GITSIZE_HISTORY_MAX_COMMITS", "GITSIZE_HISTORY_BUDGET_SECONDS"
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		want []string // in stderr; empty means success
	}{
		{name: "max-commits zero", args: []string{"--max-commits", "0"}, want: []string{"--max-commits=0 must be from 1"}},
		{name: "max-commits text", args: []string{"--max-commits", "many"}, want: []string{"invalid value"}},
		{name: "budget negative", args: []string{"--budget-seconds", "-1"}, want: []string{"--budget-seconds=-1 must be from 1"}},
		{name: "budget overflow", args: []string{"--budget-seconds", "99999999999"}, want: []string{"--budget-seconds=99999999999 must be"}},
		{name: "top zero", args: []string{"--top", "0"}, want: []string{"--top=0 must be from 1 to 100"}},
		{name: "top too large", args: []string{"--top", "101"}, want: []string{"--top=101 must be from 1 to 100"}},
		{name: "since empty", args: []string{"--since", ""}, want: []string{"--since must not be empty"}},
		{name: "since invalid", args: []string{"--since", "last week"}, want: []string{`--since="last week"`}},
		{name: "unknown flag", args: []string{"--nope"}, want: []string{"nope"}},
		{name: "stray argument", args: []string{"x"}, want: []string{"unexpected arguments: x"}},
		{name: "all env errors", env: map[string]string{commits: "1.5", budget: "0"}, want: []string{commits + `="1.5" is not a whole number`, budget + "=0 must be from 1"}},
		{name: "flag overrides bad env", env: map[string]string{commits: "x"}, args: []string{"--max-commits", "5"}},
		{name: "blank env", env: map[string]string{commits: " ", budget: ""}},
		{name: "valid env", env: map[string]string{commits: "7", budget: "60"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			out, errOut, code := runHistoryArgs(append([]string{"--repo", repo}, tc.args...)...)
			if len(tc.want) == 0 {
				if code != 0 || errOut != "" {
					t.Errorf("exit %d, stderr %q; want success", code, errOut)
				}
				return
			}
			if code != 2 || out != "" {
				t.Errorf("exit %d, stdout %q; want 2 and none", code, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(errOut, w) {
					t.Errorf("stderr lacks %q: %s", w, errOut)
				}
			}
		})
	}
}

// The environment limits must take effect, not merely validate.
func TestHistoryEnvApplies(t *testing.T) {
	repo := newRepo(t)
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(repo, name), []byte(name))
		git(t, repo, "add", ".")
		git(t, repo, "commit", "-q", "-m", name)
	}
	t.Setenv("GITSIZE_HISTORY_BUDGET_SECONDS", "120")
	t.Setenv("GITSIZE_HISTORY_MAX_COMMITS", "2")
	if out, _, code := runHistoryArgs("--repo", repo); code != 0 || !strings.Contains(out, "only the newest 2 commits") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestHistoryRepositories(t *testing.T) {
	plain := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(plain))
	if out, errOut, code := runHistoryArgs("--repo", plain); code != 2 || out != "" || !strings.Contains(errOut, "not a git repository") {
		t.Errorf("not a repository: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	repo := t.TempDir()
	git(t, repo, "init", "-q")
	if out, errOut, code := runHistoryArgs("--repo", repo); code != 0 || errOut != "" || !strings.Contains(out, "no commits yet") {
		t.Errorf("empty repository: exit %d, stderr %q\n%s", code, errOut, out)
	}
	if runtime.GOOS == "windows" {
		if _, errOut, code := runHistoryArgs("--repo", gitBashPath(t, repo)); code != 0 {
			t.Errorf("Git Bash path %s: exit %d, stderr %q", gitBashPath(t, repo), code, errOut)
		}
	}
}
