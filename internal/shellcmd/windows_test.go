package shellcmd

import (
	"reflect"
	"runtime"
	"testing"

	"github.com/ratuhin1122/gitsize-guard/internal/analyzer"
)

func withWindows(t *testing.T, on bool) {
	t.Helper()
	old := windows
	windows = on
	t.Cleanup(func() { windows = old })
}

func TestNativePath(t *testing.T) {
	tests := []struct{ in, win string }{
		{"/c/Users/x/repo", "C:/Users/x/repo"},
		{"/d", "D:/"},
		{"/c/", "C:/"},
		{"/cygdrive/e/data", "E:/data"},
		{"/tmp/msg.txt", "/tmp/msg.txt"},
		{"/cx/y", "/cx/y"},
		{"relative/c", "relative/c"},
		{"C:/already", "C:/already"},
	}
	for _, tc := range tests {
		withWindows(t, true)
		if got := nativePath(tc.in); got != tc.win {
			t.Errorf("windows: nativePath(%q) = %q, want %q", tc.in, got, tc.win)
		}
		withWindows(t, false)
		if got := nativePath(tc.in); got != tc.in {
			t.Errorf("unix: nativePath(%q) = %q, want it unchanged", tc.in, got)
		}
	}
}

func TestCmdName(t *testing.T) {
	both := map[string]string{
		"git": "git", "/usr/bin/git": "git", "git.exe": "git", "GIT.EXE": "git",
		"C:/Program Files/Git/cmd/git.exe": "git", "python.exe": "python", "bash.exe": "bash",
	}
	for _, on := range []bool{false, true} {
		withWindows(t, on)
		for in, want := range both {
			if got := cmdName(in); got != want {
				t.Errorf("windows=%v: cmdName(%q) = %q, want %q", on, in, got, want)
			}
		}
	}
	withWindows(t, true)
	for in, want := range map[string]string{`C:\Git\cmd\Git.exe`: "git", "PowerShell": "powershell", "CMD": "cmd"} {
		if got := cmdName(in); got != want {
			t.Errorf("windows: cmdName(%q) = %q, want %q", in, got, want)
		}
	}
	withWindows(t, false)
	if got := cmdName("Git"); got != "Git" {
		t.Errorf("unix: cmdName(%q) = %q; case matters outside Windows", "Git", got)
	}
}

func TestParseWindowsNames(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want []analyzer.Selection
	}{
		{"git.exe", "git.exe add x.bin", []analyzer.Selection{paths(cwd, "x.bin")}},
		{"quoted full path", `"C:/Program Files/Git/cmd/git.exe" add x.bin`, []analyzer.Selection{paths(cwd, "x.bin")}},
		{"cmd //c quoted", `cmd //c "git add x.bin"`, []analyzer.Selection{paths(cwd, "x.bin")}},
		{"cmd /c words", "cmd /c git add x.bin", []analyzer.Selection{paths(cwd, "x.bin")}},
		{"cmd.exe /C", `cmd.exe /C "git add a.bin && git commit -m 'two words'"`, []analyzer.Selection{paths(cwd, "a.bin"), staged(cwd)}},
		{"powershell -Command", `powershell -NoProfile -ExecutionPolicy Bypass -Command "git add x.bin"`, []analyzer.Selection{paths(cwd, "x.bin")}},
		{"pwsh -c", `pwsh -c 'git add x.bin'`, []analyzer.Selection{paths(cwd, "x.bin")}},
		{"powershell positional", `powershell git add x.bin`, []analyzer.Selection{paths(cwd, "x.bin")}},
		{"powershell variable is estimated", `powershell -Command 'git add $env:F'`, []analyzer.Selection{pending(cwd)}},
		{"cmd variable is estimated", `cmd /c "git add %F%"`, []analyzer.Selection{paths(cwd, "%F%"), pending(cwd)}},
		{"pwsh script file is opaque", "pwsh deploy.ps1", nil},
		{"powershell encoded is opaque", "powershell -EncodedCommand ZwBpAHQA", nil},
		{"encoded but mentions git add", "powershell -enc x git add y", []analyzer.Selection{pending(cwd)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Selections(tc.cmd, cwd, home, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Selections(%q)\n got: %+v\nwant: %+v", tc.cmd, got, tc.want)
			}
		})
	}
}

func TestParseLauncherUnseen(t *testing.T) {
	tests := []struct {
		cmd  string
		want bool
	}{
		{"python.exe -c \"import subprocess; subprocess.run(['git','add','x'])\" && git commit -m x", true},
		{"py -3 -c \"import os; os.system('git add -A')\" && git commit -m x", true},
		{"bash.exe -c 'git add big.bin' && git commit -m x", true},
		{`powershell -Command "git add big.bin" && git commit -m x`, true},
		{`cmd //c "git add big.bin" && git commit -m x`, true},
		{"pwsh deploy.ps1 && git commit -m x", true},
		// One-liners that provably only print.
		{`python -c "print('git is fine')" && git commit -m x`, false},
		{`python3 -c 'print("git add", 1 + 2, sep="-")' && git commit -m x`, false},
		{`node -e "console.log('git commit')" && git commit -m x`, false},
		{`ruby -e "puts 'git add'" && git commit -m x`, false},
		{`perl -e 'print "git add\n"' && git commit -m x`, false},
		// Anything that might run code is still treated as changing the index.
		{`python -c "import os; print('git')" && git commit -m x`, true},
		{`python -c "print(f'{__import__(\"os\").system(\"git add -A\")}')" && git commit -m x`, true},
		{`python -c "print(open('x').read(), 'git')" && git commit -m x`, true},
		{"node -e \"console.log(`${require('child_process').execSync('git add -A')}`)\" && git commit -m x", true},
		{`ruby -e 'puts "#{system("git add -A")}"' && git commit -m x`, true},
		{`perl -e 'print "@{[system("git add -A")]}"' && git commit -m x`, true},
		{`python -c "print('git')  # comment" && git commit -m x`, true},
		{`python -c "print('''git''')" && git commit -m x`, false},
		{`python -c "print('unterminated git) && git commit -m x`, true},
	}
	for _, tc := range tests {
		if got := Parse(tc.cmd, cwd, home, nil).Unseen; got != tc.want {
			t.Errorf("Parse(%q).Unseen = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestParseGitBashForms(t *testing.T) {
	// Drive paths only resolve with Windows path rules (filepath.IsAbs,
	// filepath.Join), which the windows flag cannot switch on elsewhere.
	// Git Bash paths never reach the parser on other systems.
	if runtime.GOOS != "windows" {
		t.Skip("drive-letter paths need Windows path rules")
	}
	withWindows(t, true)
	for _, tc := range []struct{ cmd, dir string }{
		{"cd /cygdrive/d/proj && git add .", "D:/proj"},
		{"git -C /e/x add .", "E:/x"},
	} {
		got := Selections(tc.cmd, cwd, home, nil)
		if len(got) != 1 || got[0].Dir != resolve(cwd, tc.dir) {
			t.Errorf("Selections(%q) = %+v, want dir %s", tc.cmd, got, tc.dir)
		}
	}
	// A Git Bash path used as a pathspec reaches git as a drive path.
	got := Selections("git add /c/repo/big.bin", cwd, home, nil)
	if len(got) != 1 || got[0].Pathspecs[0] != "C:/repo/big.bin" {
		t.Errorf("pathspec = %+v, want C:/repo/big.bin", got)
	}
	// MSYS roots are outside the working directory, never joined to it.
	if p := Parse("echo hi > /tmp/msg.txt && git add -A", cwd, home, nil); p.Unseen {
		t.Errorf("redirect to /tmp counted as a working-tree change")
	}
	if p := Parse("echo hi > /usr/x.txt && git add -A", cwd, home, nil); !p.Unseen {
		t.Errorf("redirect outside temp dirs must still count")
	}
}
