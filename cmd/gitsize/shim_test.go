package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These tests exercise hooks/pretooluse-gitsize.sh, the shim Claude Code runs.

func repoRootDir(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func runShim(t *testing.T, shim, dir string, env []string, payload string) (string, int) {
	t.Helper()
	cmd := exec.Command(shimBash(t), shim)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("running shim: %v", err)
	}
	return stdout.String(), code
}

// shimBash returns the bash Claude Code runs hooks with. On Windows that is
// Git Bash, found next to git; the bash.exe on PATH is usually WSL's.
func shimBash(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		p, err := exec.LookPath("bash")
		if err != nil {
			t.Skip("bash not found on PATH")
		}
		return p
	}
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found on PATH, so Git Bash can't be located")
	}
	for dir := filepath.Dir(gitExe); ; dir = filepath.Dir(dir) {
		for _, c := range []string{filepath.Join(dir, "bin", "bash.exe"), filepath.Join(dir, "usr", "bin", "bash.exe")} {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
		if filepath.Dir(dir) == dir {
			t.Skip("Git Bash not found near " + gitExe)
		}
	}
}

// shPath spells a native directory the way bash expects it in PATH.
func shPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	if v := filepath.VolumeName(p); len(v) == 2 && v[1] == ':' {
		return "/" + strings.ToLower(v[:1]) + filepath.ToSlash(p[2:])
	}
	return filepath.ToSlash(p)
}

// exe is the platform's executable suffix.
func exe() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func thisShim(t *testing.T) string {
	return filepath.Join(repoRootDir(t), "hooks", "pretooluse-gitsize.sh")
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	writeFile(t, path, []byte("#!/bin/sh\n"+body+"\n"))
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func bashPayload(command string) string {
	return `{"tool_name":"Bash","tool_input":{"command":"` + command + `"}}`
}

// copySource copies the plugin (source and hook) so a test can change it.
func copySource(t *testing.T) string {
	t.Helper()
	src, dst := repoRootDir(t), filepath.Join(t.TempDir(), "plugin")
	for _, part := range []string{"go.mod", "cmd", "internal", "hooks"} {
		err := filepath.WalkDir(filepath.Join(src, part), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(src, p)
			if d.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			info, _ := d.Info()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), data, info.Mode().Perm())
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func goOnSystemPath() bool {
	for _, p := range []string{"/usr/bin/go", "/bin/go"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func TestShimNeverRunsRepositoryBinaries(t *testing.T) {
	repo := newRepo(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	evil := `echo "$0" >> ` + marker + `; exit 1`
	for _, name := range []string{"gitsize", "cat", "dirname", "uname", "grep", "sed", "cksum", "find", "head", "git"} {
		writeScript(t, filepath.Join(repo, name), evil)
		writeScript(t, filepath.Join(repo, "node_modules", ".bin", name), evil)
	}
	writeScript(t, filepath.Join(repo, "bin", "gitsize"), evil)
	writeScript(t, filepath.Join(repo, "c:", "gitsize"), evil) // a drive-letter path is relative outside Windows

	env := []string{
		// Relative entries first: they would win over the system tools if trusted.
		"PATH=.:./node_modules/.bin:/usr/bin:/bin",
		"HOME=" + t.TempDir(),
		"CLAUDE_PLUGIN_DATA=" + t.TempDir(),
		"GITSIZE_BIN=c:/gitsize", // relative here, so it would resolve inside the repository
	}
	out, code := runShim(t, thisShim(t), repo, env, bashPayload("git add big.bin"))
	if code != 0 {
		t.Errorf("shim exited %d, want 0", code)
	}
	if ran, err := os.ReadFile(marker); err == nil {
		t.Fatalf("the shim executed programs from the working repository:\n%s", ran)
	}
	if !goOnSystemPath() && !strings.Contains(out, `"ask"`) {
		t.Errorf("with no usable binary the shim should ask and say the guard is inactive; got %q", out)
	}
}

func TestShimUsesGitsizeBinAndFailsOpen(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-gitsize")
	writeScript(t, fake, `cat >/dev/null; echo '{"hookSpecificOutput":{"permissionDecision":"deny"}}'`)
	env := []string{"PATH=/usr/bin:/bin", "GITSIZE_BIN=" + fake} // HOME deliberately unset

	out, code := runShim(t, thisShim(t), dir, env, bashPayload("git add x"))
	if code != 0 || !strings.Contains(out, `"deny"`) {
		t.Errorf("GITSIZE_BIN: exit %d, output %q; want 0 with the binary's decision", code, out)
	}

	crash := filepath.Join(dir, "crash")
	writeScript(t, crash, `cat >/dev/null; echo 'panic: boom' >&2; echo partial; exit 2`)
	env[1] = "GITSIZE_BIN=" + crash
	out, code = runShim(t, thisShim(t), dir, env, bashPayload("git add x"))
	if code != 0 || !strings.Contains(out, `"ask"`) || !strings.Contains(out, "could not run") {
		t.Errorf("crashing binary on git staging: exit %d, output %q; want 0 and ask decision", code, out)
	}

	empty := filepath.Join(dir, "empty")
	writeScript(t, empty, `cat >/dev/null; exit 2`)
	env[1] = "GITSIZE_BIN=" + empty
	out, code = runShim(t, thisShim(t), dir, env, bashPayload("git add x"))
	if code != 0 || !strings.Contains(out, `"ask"`) || !strings.Contains(out, "could not run") {
		t.Errorf("empty output binary on git staging: exit %d, output %q; want 0 and ask decision", code, out)
	}

	out, code = runShim(t, thisShim(t), dir, env, bashPayload("ls -la"))
	if code != 0 || out != "" {
		t.Errorf("crashing binary on non-git command: exit %d, output %q; want 0 and no decision (fail open)", code, out)
	}
}

func TestShimFallbackLooksOnlyAtTheCommand(t *testing.T) {
	plugin := t.TempDir() // a hook with no source to build and no binary
	shim := filepath.Join(plugin, "hooks", "pretooluse-gitsize.sh")
	data, err := os.ReadFile(thisShim(t))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, shim, data)
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}

	tests := []struct {
		payload string
		ask     bool
	}{
		{`{"tool_name":"Bash","tool_input":{"command":"ls -la"},"cwd":"/src/git/commitizen"}`, false},
		{`{"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}`, true},
		{`{"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}`, true},
		{"{\n  \"tool_name\": \"Bash\",\n  \"tool_input\": {\n    \"command\":\n      \"git add big.bin\"\n  }\n}", true},
		{"{\n  \"tool_name\": \"Bash\",\n  \"tool_input\": {\n    \"command\": \"python3 -c '...' &&\\n  git update-index --add model.bin\"\n  }\n}", true},
		{"{\n  \"tool_name\": \"Bash\",\n  \"tool_input\": {\n    \"command\":\n      \"ls -la\"\n  }\n}", false},
		{`{"tool_name":"Write","tool_input":{"file_path":"git-add.txt","content":"x"}}`, false},
	}
	for _, tc := range tests {
		out, _ := runShim(t, shim, plugin, env, tc.payload)
		if got := strings.Contains(out, `"ask"`); got != tc.ask {
			t.Errorf("payload %s: ask=%v (output %q), want %v", tc.payload, got, out, tc.ask)
		}
	}
}

// waitForBuild waits until no background build holds a lock under data.
func waitForBuild(t *testing.T, data string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Minute)
	for {
		locks, _ := filepath.Glob(filepath.Join(data, "bin", "*", ".lock"))
		if len(locks) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("background build still running after 5 minutes: %v", locks)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestShimBuildsFromSource(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped in -short mode")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found on PATH")
	}
	plugin := copySource(t)
	shim := filepath.Join(plugin, "hooks", "pretooluse-gitsize.sh")
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	data := t.TempDir()
	t.Cleanup(func() { waitForBuild(t, data) }) // before TempDir removes data

	env := append(os.Environ(),
		"PATH="+shPath(filepath.Dir(goBin))+":/usr/bin:/bin",
		"CLAUDE_PLUGIN_DATA="+data,
		"GITSIZE_FAILURE_MB=2",
		"GOOS=plan9", "GOARCH=386", "GOFLAGS=-mod=vendor", // must not leak into the build
	)
	decide := func(env []string, command string) string {
		t.Helper()
		out, code := runShim(t, shim, repo, env, bashPayload(command))
		if code != 0 {
			t.Fatalf("shim exited %d, output %q", code, out)
		}
		return out
	}
	deny := func(env []string) {
		t.Helper()
		if out := decide(env, "git add big.bin"); !strings.Contains(out, `"deny"`) || !strings.Contains(out, "big.bin") {
			t.Fatalf("output %q; want a deny naming big.bin", out)
		}
	}
	built := func() time.Time {
		t.Helper()
		bins, _ := filepath.Glob(filepath.Join(data, "bin", "*", "gitsize"+exe()))
		if len(bins) != 1 {
			t.Fatalf("expected one cached binary, found %v", bins)
		}
		info, err := os.Stat(bins[0])
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}

	// Empty cache: the hook call does not compile. Staging asks, other
	// commands pass, and the build finishes in the background.
	start := time.Now()
	if out := decide(env, "git add big.bin"); !strings.Contains(out, `"ask"`) || !strings.Contains(out, "still building") {
		t.Fatalf("first call: output %q; want an ask saying the guard is still building", out)
	}
	t.Logf("first call with an empty cache returned in %v", time.Since(start))
	if out := decide(env, "ls -la"); out != "" {
		t.Errorf("non-git command during the build: output %q, want none", out)
	}
	waitForBuild(t, data)
	t.Logf("background build finished %v after the first call", time.Since(start))
	start = time.Now()
	deny(env)
	t.Logf("warm call returned in %v", time.Since(start))
	first := built()

	deny(env) // unchanged source: reuse
	waitForBuild(t, data)
	if !built().Equal(first) {
		t.Error("the cached binary was rebuilt although the source did not change")
	}

	// Without go on PATH, an up-to-date cached binary is still used.
	stubDir := t.TempDir()
	writeScript(t, filepath.Join(stubDir, "go"), "exit 1")
	deny(append(env, "PATH="+shPath(stubDir)+":/usr/bin:/bin"))

	// Touching the source without changing it keeps the build...
	future := time.Now().Add(time.Hour)
	src := filepath.Join(plugin, "internal", "analyzer", "types.go")
	if err := os.Chtimes(src, future, future); err != nil {
		t.Fatal(err)
	}
	deny(env)
	waitForBuild(t, data)
	if !built().Equal(first) {
		t.Error("the cached binary was rebuilt although only an mtime changed")
	}

	// ...while changing its content triggers a background rebuild, and the
	// older binary keeps guarding meanwhile.
	f, err := os.OpenFile(src, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("\n// changed\n")
	f.Close()
	deny(env)
	waitForBuild(t, data)
	if built().Equal(first) {
		t.Error("the cached binary was not rebuilt after the source changed")
	}
	deny(env)
}

// Two hook calls racing on an empty cache start one build and end with one
// healthy binary.
func TestShimColdStartRace(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped in -short mode")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found on PATH")
	}
	plugin := copySource(t)
	shim := filepath.Join(plugin, "hooks", "pretooluse-gitsize.sh")
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	data := t.TempDir()
	t.Cleanup(func() { waitForBuild(t, data) })
	env := append(os.Environ(),
		"PATH="+shPath(filepath.Dir(goBin))+":/usr/bin:/bin",
		"CLAUDE_PLUGIN_DATA="+data,
		"GITSIZE_FAILURE_MB=2",
	)

	outs := make(chan string, 2)
	for i := 0; i < 2; i++ {
		go func() {
			out, _ := runShim(t, shim, repo, env, bashPayload("git add big.bin"))
			outs <- out
		}()
	}
	for i := 0; i < 2; i++ {
		if out := <-outs; !strings.Contains(out, `"ask"`) && !strings.Contains(out, `"deny"`) {
			t.Errorf("racing call %d: output %q, want ask (building) or deny", i+1, out)
		}
	}
	waitForBuild(t, data)

	entries, _ := filepath.Glob(filepath.Join(data, "bin", "*", "*"))
	hidden, _ := filepath.Glob(filepath.Join(data, "bin", "*", ".*"))
	bins, _ := filepath.Glob(filepath.Join(data, "bin", "*", "gitsize"+exe()))
	if len(bins) != 1 || len(hidden) != 0 {
		t.Fatalf("want exactly one binary and no leftovers; files %v, hidden %v", entries, hidden)
	}
	if out, err := exec.Command(bins[0], "help").CombinedOutput(); err != nil {
		t.Fatalf("cached binary is not healthy: %v\n%s", err, out)
	}
	out, _ := runShim(t, shim, repo, env, bashPayload("git add big.bin"))
	if !strings.Contains(out, `"deny"`) {
		t.Errorf("after the build: output %q, want deny", out)
	}
}

// A build that fails is not retried on every call: until it is retried, git
// staging commands get the "inactive" ask rather than "still building".
func TestShimFailedBuildIsNotRetriedEveryCall(t *testing.T) {
	plugin := copySource(t)
	shim := filepath.Join(plugin, "hooks", "pretooluse-gitsize.sh")
	data := t.TempDir()
	t.Cleanup(func() { waitForBuild(t, data) })
	stubDir := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	writeScript(t, filepath.Join(stubDir, "go"), "echo x >> '"+shPath(calls)+"'; exit 1")
	env := []string{"PATH=" + shPath(stubDir) + ":/usr/bin:/bin", "HOME=" + t.TempDir(), "CLAUDE_PLUGIN_DATA=" + data}

	out, _ := runShim(t, shim, t.TempDir(), env, bashPayload("git add x"))
	if !strings.Contains(out, "still building") {
		t.Fatalf("first call: %q, want still building", out)
	}
	waitForBuild(t, data)
	for i := 0; i < 2; i++ {
		out, _ = runShim(t, shim, t.TempDir(), env, bashPayload("git add x"))
		if !strings.Contains(out, `"ask"`) || !strings.Contains(out, "inactive") {
			t.Fatalf("after a failed build: %q, want the inactive ask", out)
		}
	}
	waitForBuild(t, data)
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "x") != 1 {
		t.Errorf("go was run %d times, want 1", strings.Count(string(b), "x"))
	}
}
