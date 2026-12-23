package shellcmd

import (
	"path/filepath"
	"runtime"
	"strings"
)

// windows is a variable so tests can exercise both behaviours.
var windows = runtime.GOOS == "windows"

// nativePath maps the drive forms Git Bash (MSYS) uses on Windows, /c/x and
// /cygdrive/c/x, to C:/x. Other paths are returned unchanged. Outside
// Windows it is the identity.
func nativePath(p string) string {
	if !windows {
		return p
	}
	rest := p
	if r, ok := strings.CutPrefix(p, "/cygdrive/"); ok {
		rest = "/" + r
	}
	if len(rest) >= 2 && rest[0] == '/' && isLetter(rest[1]) && (len(rest) == 2 || rest[2] == '/' || rest[2] == '\\') {
		return strings.ToUpper(rest[1:2]) + ":/" + strings.TrimLeft(rest[2:], `/\`)
	}
	return p
}

// NativePath is nativePath for paths given to the CLI itself.
func NativePath(p string) string { return nativePath(p) }

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// isAbs reports whether p does not depend on the current directory. On
// Windows a path rooted with / (an MSYS root such as /tmp or /usr) counts:
// Git Bash resolves it under its own install, never under the cwd.
func isAbs(p string) bool {
	p = nativePath(p)
	if filepath.IsAbs(p) {
		return true
	}
	return windows && (strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)) && !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `\\`)
}

// cmdName normalizes a command word for lookup: directories are stripped,
// and on Windows (or for a .exe from WSL) the case and a trailing .exe too,
// so C:/Program Files/Git/cmd/git.exe and GIT.EXE both name git.
func cmdName(s string) string {
	if i := strings.LastIndexAny(s, sepChars()); i >= 0 {
		s = s[i+1:]
	}
	if windows || strings.HasSuffix(strings.ToLower(s), ".exe") {
		s = strings.ToLower(s)
		s = strings.TrimSuffix(s, ".exe")
	}
	return s
}

func sepChars() string {
	if windows {
		return `/\`
	}
	return "/"
}
