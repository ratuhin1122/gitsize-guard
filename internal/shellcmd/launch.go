package shellcmd

import (
	"strings"
)

// launcherScript returns the command line that cmd /c, powershell -Command
// or pwsh -c runs. ok is false when it cannot be known statically: a script
// file, an encoded command, stdin, a variable, or another working directory.
func launcherScript(base string, args []word) (string, bool) {
	if base == "cmd" {
		for i, a := range args {
			if a.dynamic {
				return "", false
			}
			t := strings.ToLower(a.text)
			if strings.HasPrefix(t, "//") { // Git Bash spells /c as //c
				t = t[1:]
			}
			if !strings.HasPrefix(t, "/") {
				return "", false
			}
			if t == "/c" || t == "/k" {
				return joinWords(args[i+1:])
			}
		}
		return "", false
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a.dynamic {
			return "", false
		}
		t := strings.ToLower(a.text)
		if !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "/") {
			if base == "pwsh" {
				return "", false // pwsh runs a positional argument as a script file
			}
			return joinWords(args[i:]) // powershell runs it as a command
		}
		name := strings.TrimLeft(t, "-/")
		switch {
		case name == "c" || len(name) >= 2 && strings.HasPrefix("command", name):
			if i+1 < len(args) && args[i+1].text == "-" {
				return "", false // read from stdin
			}
			return joinWords(args[i+1:])
		case name == "cwa" || name == "commandwithargs":
			if i+1 >= len(args) || args[i+1].dynamic {
				return "", false
			}
			return args[i+1].text, true
		case name == "e" || name == "ec" || strings.HasPrefix("encodedcommand", name) && len(name) >= 2,
			name == "f" || strings.HasPrefix("file", name) && len(name) >= 2,
			name == "wd" || strings.HasPrefix("workingdirectory", name) && len(name) >= 2:
			return "", false
		case psValueOpts[name]:
			i++
		}
	}
	return "", false
}

// psValueOpts are PowerShell options that take a value.
var psValueOpts = map[string]bool{
	"ex": true, "ep": true, "executionpolicy": true, "w": true, "windowstyle": true,
	"v": true, "version": true, "if": true, "inputformat": true, "o": true, "of": true,
	"outputformat": true, "psconsolefile": true, "config": true, "configurationname": true,
	"configurationfile": true, "settingsfile": true, "custompipename": true,
	"ea": true, "encodedarguments": true,
}

// joinWords rebuilds a command line from words, quoting those with spaces.
func joinWords(ws []word) (string, bool) {
	if len(ws) == 0 {
		return "", false
	}
	if len(ws) == 1 { // the usual quoted script: cmd /c "a && b"
		return ws[0].text, !ws[0].dynamic
	}
	parts := make([]string, len(ws))
	for i, w := range ws {
		if w.dynamic {
			return "", false
		}
		t := w.text
		if t == "" || strings.ContainsAny(t, " \t\n'\"") {
			t = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(t) + `"`
		}
		parts[i] = t
	}
	return strings.Join(parts, " "), true
}

// inertIdents are the only names an interpreter one-liner may use to count
// as printing text and nothing else.
var inertIdents = map[string]map[string]bool{
	"python": set("print", "len", "str", "int", "float", "sum", "min", "max", "abs", "round",
		"repr", "sorted", "range", "True", "False", "None", "sep", "end", "and", "or", "not",
		"in", "is", "if", "else", "for"),
	"node": set("console", "log", "error", "info", "warn", "true", "false", "null", "undefined"),
	"ruby": set("puts", "print", "p", "true", "false", "nil"),
	"perl": set("print", "say"),
	"php":  set("echo", "print"),
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// inertScript reports whether an interpreter one-liner can be told, safely,
// to only print text: outside string literals it uses nothing but the names
// in inertIdents, and no string can run code (f-strings, template literals,
// Ruby/Perl/PHP interpolation). Anything else is assumed to change files and
// may run git.
func inertScript(base, script string) bool {
	lang := base
	switch {
	case base == "py" || strings.HasPrefix(base, "python"):
		lang = "python"
	}
	allowed := inertIdents[lang]
	if allowed == nil {
		return false
	}
	src := []rune(script)
	var ident []rune
	flush := func() bool {
		ok := len(ident) == 0 || allowed[string(ident)]
		ident = ident[:0]
		return ok
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || len(ident) > 0 && c >= '0' && c <= '9':
			ident = append(ident, c)
			continue
		case c > 127:
			return false
		}
		if !flush() {
			return false
		}
		switch c {
		case '\'', '"':
			end, interp := skipString(src, i, lang)
			if end < 0 || interp {
				return false
			}
			i = end
		case '`', '$', '@', '#', '\\': // template literals, variables, decorators, comments, escapes
			return false
		}
	}
	return flush()
}

// skipString returns the index of the quote closing the string that starts
// at src[i], or -1, and whether its contents can run code.
func skipString(src []rune, i int, lang string) (int, bool) {
	q := src[i]
	triple := lang == "python" && i+2 < len(src) && src[i+1] == q && src[i+2] == q
	start := i + 1
	if triple {
		start = i + 3
	}
	interp := false
	for j := start; j < len(src); j++ {
		c := src[j]
		if c == '\\' {
			j++
			continue
		}
		if q == '"' {
			switch lang {
			case "ruby":
				interp = interp || c == '#'
			case "perl":
				interp = interp || c == '$' || c == '@'
			case "php":
				interp = interp || c == '$' || c == '{'
			}
		}
		if c != q {
			continue
		}
		if !triple {
			return j, interp
		}
		if j+2 < len(src) && src[j+1] == q && src[j+2] == q {
			return j + 2, interp
		}
	}
	return -1, interp
}
