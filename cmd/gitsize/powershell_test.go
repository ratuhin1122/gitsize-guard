package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func powershell(cwd, command string) map[string]any {
	p := bash(cwd, command)
	p["tool_name"] = "PowerShell"
	return p
}

func TestHookPowerShell(t *testing.T) {
	clearThresholdEnv(t)
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "big.bin"), randomBytes(t, 3*mib))
	writeFile(t, filepath.Join(repo, "small.txt"), []byte("hi\n"))
	repoPS := strings.ReplaceAll(filepath.ToSlash(repo), "/", `\`)

	tests := []struct {
		name, cwd, cmd string
		want           string
	}{
		{"large file", repo, "git add big.bin", "deny"},
		{"git.exe", repo, "git.exe add big.bin", "deny"},
		{"Set-Location with a Windows path", t.TempDir(), "Set-Location '" + repoPS + "'; git add .", "deny"},
		{"small file", repo, "git add small.txt", ""},
		{"not git", repo, "Get-ChildItem -Recurse | Measure-Object", ""},
		{"read-only git", repo, "git status", ""},
		{"variable asks", repo, "$f = 'big.bin'; git add $f", "ask"},
		{"unreadable form asks", repo, "Start-Process git -ArgumentList 'add','big.bin' -Wait", "ask"},
		{"files changed first", repo, "Copy-Item big.bin copy.bin; git add -A", "deny"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := hook(t, powershell(tc.cwd, tc.cmd))
			if got != tc.want {
				t.Fatalf("decision = %q, want %q (reason: %s)", got, tc.want, reason)
			}
		})
	}
}

func TestHookPowerShellMalformedAsks(t *testing.T) {
	var stdout, stderr bytes.Buffer
	run([]string{"hook"}, strings.NewReader(`{"tool_name":"PowerShell","tool_input":{"command":"git add big.bin"`), &stdout, &stderr)
	if !strings.Contains(stdout.String(), `"ask"`) {
		t.Errorf("malformed PowerShell payload with git add: got %q, want ask", stdout.String())
	}
}

func TestHookMatchersIncludePowerShell(t *testing.T) {
	for _, f := range []string{"hooks/hooks.json", ".claude/settings.json"} {
		data, err := os.ReadFile(filepath.Join(repoRootDir(t), filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Hooks struct {
				PreToolUse []struct{ Matcher string } `json:"PreToolUse"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if len(cfg.Hooks.PreToolUse) == 0 {
			t.Fatalf("%s: no PreToolUse hook", f)
		}
		re, err := regexp.Compile("^(" + cfg.Hooks.PreToolUse[0].Matcher + ")$")
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range []string{"Bash", "PowerShell", "Write"} {
			if !re.MatchString(tool) {
				t.Errorf("%s: matcher %q does not match %s", f, cfg.Hooks.PreToolUse[0].Matcher, tool)
			}
		}
	}
}
