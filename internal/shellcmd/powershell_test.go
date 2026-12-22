package shellcmd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ratuhin1122/gitsize-guard/internal/analyzer"
)

func TestParsePowerShell(t *testing.T) {
	other := native("/other")
	otherPS := strings.ReplaceAll(other, "/", `\`) // C:\other on Windows
	tests := []struct {
		name       string
		cmd        string
		want       []analyzer.Selection
		unresolved bool
		unseen     bool
	}{
		{"not git", "Get-ChildItem -Force", nil, false, false},
		{"read-only git", "git status; git log -1", nil, false, false},
		{"add", "git add big.bin", []analyzer.Selection{paths(cwd, "big.bin")}, false, false},
		{"git.exe and commit", "git.exe add big.bin; git commit -m 'x'", []analyzer.Selection{paths(cwd, "big.bin"), staged(cwd)}, false, false},
		{"call operator", `& "C:\Program Files\Git\cmd\git.exe" add big.bin`, []analyzer.Selection{paths(cwd, "big.bin")}, false, false},
		{"backslash pathspec", `git add sub\big.bin`, []analyzer.Selection{paths(cwd, "sub/big.bin")}, false, false},
		{"Set-Location", "Set-Location -Path " + otherPS + "; git add .", []analyzer.Selection{paths(other, ".")}, false, false},
		{"sl alias", "sl " + otherPS + " && git add .", []analyzer.Selection{paths(other, ".")}, false, false},
		{"Push/Pop-Location", "Push-Location sub; git add a; Pop-Location; git add b", []analyzer.Selection{paths(cwd+"/sub", "a"), paths(cwd, "b")}, false, false},
		{"-C", "git -C sub add x.bin", []analyzer.Selection{paths(cwd+"/sub", "x.bin")}, false, false},
		{"files changed first", "Copy-Item C:\\big.bin .; git add -A", []analyzer.Selection{paths(cwd, ":/")}, false, true},
		{"variable", "git add $f", nil, true, false},
		{"env var", "$env:GIT_DIR = 'x'; git add y", nil, true, false},
		{"script block", "Get-ChildItem *.bin | ForEach-Object { git add $_ }", nil, true, false},
		{"here-string", "git commit -F @'\nmsg\n'@", nil, true, false},
		{"backtick escape", "git add `\n big.bin", nil, true, false},
		{"Start-Process", "Start-Process git -ArgumentList 'add','big.bin'", nil, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := ParsePowerShell(tc.cmd, cwd, home, nil)
			if !reflect.DeepEqual(p.Selections, tc.want) {
				t.Errorf("Selections\n got: %+v\nwant: %+v", p.Selections, tc.want)
			}
			if got := len(p.Unresolved) > 0; got != tc.unresolved {
				t.Errorf("Unresolved = %q, want unresolved=%v", p.Unresolved, tc.unresolved)
			}
			if p.Unseen != tc.unseen {
				t.Errorf("Unseen = %v, want %v", p.Unseen, tc.unseen)
			}
		})
	}
}
