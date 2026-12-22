package shellcmd

import (
	"regexp"
	"strings"
)

var (
	// psLocation maps PowerShell's location cmdlets and aliases, in command
	// position, to the shell builtins the parser tracks.
	psLocation = regexp.MustCompile(`(?i)(^|[;\n(|]|&&)(\s*)(set-location|sl|chdir|cd|push-location|pushd|pop-location|popd)\b`)
	// psCall drops the call operator: & git add x, & "C:\...\git.exe" add x.
	psCall = regexp.MustCompile(`(^|[;\n(|]|&&)(\s*)&\s+`)
)

// ParsePowerShell returns what a PowerShell tool command would stage or
// commit when run from cwd. Commands that do not mention git with a staging
// verb return an empty Plan. Otherwise the command is analyzed with the shell
// parser when it uses only syntax both shells read the same way (backslashes
// are taken literally, as PowerShell does); when it uses variables, script
// blocks, here-strings or backtick escapes, or nothing it stages can be
// found, the Plan is Unresolved so the caller asks.
func ParsePowerShell(command, cwd, home string, alias AliasFunc) Plan {
	if !gitRe.MatchString(command) || !verbRe.MatchString(command) {
		return Plan{}
	}
	if strings.ContainsAny(command, "$`@{}%") {
		return Plan{Unresolved: []string{"a PowerShell command using variables, script blocks, here-strings or escapes"}}
	}
	script := strings.ReplaceAll(command, `\`, "/")
	script = psCall.ReplaceAllString(script, "$1$2")
	script = psLocation.ReplaceAllStringFunc(script, func(m string) string {
		sub := psLocation.FindStringSubmatch(m)
		name := "cd"
		switch strings.ToLower(sub[3]) {
		case "push-location", "pushd":
			name = "pushd"
		case "pop-location", "popd":
			name = "popd"
		}
		return sub[1] + sub[2] + name
	})
	p := Parse(script, cwd, home, alias)
	if len(p.Selections) == 0 && len(p.Unresolved) == 0 && !p.Unseen {
		p.unresolved("a PowerShell command that mentions git staging in a form gitsize-guard can't read")
	}
	return p
}
