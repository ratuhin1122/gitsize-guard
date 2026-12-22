package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// gitBashPath turns C:\Users\x\repo into /c/Users/x/repo, the form Git Bash uses.
func gitBashPath(t *testing.T, p string) string {
	t.Helper()
	vol := filepath.VolumeName(p)
	if len(vol) != 2 || vol[1] != ':' {
		t.Fatalf("path %q has no drive letter", p)
	}
	return "/" + strings.ToLower(vol[:1]) + filepath.ToSlash(p[len(vol):])
}

// Bug 1: Git Bash /c/... paths are absolute, not relative to cwd.
func TestHookGitBashPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Git Bash drive paths only exist on Windows")
	}
	clearThresholdEnv(t)
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	r := gitBashPath(t, repo)
	elsewhere := t.TempDir()

	tests := []struct{ name, cmd string }{
		{"control: C:/ form", `cd "` + filepath.ToSlash(repo) + `" && git add big.bin`},
		{"cd then add", `cd "` + r + `" && git add big.bin`},
		{"-C", `git -C "` + r + `" add big.bin`},
		{"--git-dir and --work-tree", `git --git-dir="` + r + `/.git" --work-tree="` + r + `" add big.bin`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := hook(t, bash(elsewhere, tc.cmd))
			if got != "deny" {
				t.Fatalf("decision = %q, want deny (reason: %s)", got, reason)
			}
			if !strings.Contains(reason, "big.bin") {
				t.Errorf("reason %q does not mention big.bin", reason)
			}
		})
	}
}

// Bug 2: Windows executable names and launchers must be recognised.
func TestHookWindowsLaunchers(t *testing.T) {
	clearThresholdEnv(t)
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	const py = `"import subprocess; subprocess.run(['git','add','big.bin'])"`

	tests := []struct {
		name, cmd string
		want      []string // accepted decisions
	}{
		{"git.exe", "git.exe add big.bin", []string{"deny"}},
		{"full path to git.exe", `"C:/Program Files/Git/cmd/git.exe" add big.bin`, []string{"deny"}},
		{"python.exe -c", "python.exe -c " + py + " && git commit -m x", []string{"deny", "ask"}},
		{"py -c", "py -c " + py + " && git commit -m x", []string{"deny", "ask"}},
		{"bash.exe -c", "bash.exe -c 'git add big.bin' && git commit -m x", []string{"deny", "ask"}},
		{"powershell -Command", `powershell -Command "git add big.bin" && git commit -m x`, []string{"deny", "ask"}},
		{"cmd //c", `cmd //c "git add big.bin" && git commit -m x`, []string{"deny", "ask"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := hook(t, bash(repo, tc.cmd))
			for _, w := range tc.want {
				if got == w {
					return
				}
			}
			t.Fatalf("decision = %q, want one of %q (reason: %s)", got, tc.want, reason)
		})
	}
}

// Bug 3: a cd or -C target that does not exist must not be skipped silently.
func TestHookMissingTarget(t *testing.T) {
	clearThresholdEnv(t)
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	gone := filepath.ToSlash(filepath.Join(t.TempDir(), "gone"))

	tests := []struct{ name, cmd string }{
		{"cd relative", "cd nope && git add big.bin"},
		{"cd absolute", `cd "` + gone + `" && git add big.bin`},
		{"-C relative", "git -C nope add big.bin"},
		{"-C absolute", `git -C "` + gone + `" add big.bin`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := hook(t, bash(repo, tc.cmd))
			if got != "ask" {
				t.Fatalf("decision = %q, want ask (reason: %s)", got, reason)
			}
		})
	}
}

// Bug 4: writing a commit message to /tmp does not create files in the repository.
func TestHookTmpMessageFile(t *testing.T) {
	clearThresholdEnv(t)
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "small.txt"), []byte("hello\n"))
	cmd := "cat > /tmp/msg.txt <<EOF\nfix: tiny change\nEOF\ngit add -A && git commit -F /tmp/msg.txt"
	if got, reason := hook(t, bash(repo, cmd)); got != "" {
		t.Fatalf("decision = %q, want none (reason: %s)", got, reason)
	}
}
