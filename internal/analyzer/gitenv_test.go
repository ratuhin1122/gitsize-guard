package analyzer

import (
	"os"
	"strings"
	"testing"
)

// TestMain isolates the tests from the developer's git setup: inherited GIT_*
// variables (e.g. GIT_INDEX_FILE when run from a pre-commit hook), global and
// system config (hooksPath, templates, autocrlf), and gitsize's own settings.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") || strings.HasPrefix(k, "GITSIZE_") {
			os.Unsetenv(k)
		}
	}
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// Setup commands such as git commit start maintenance in the background,
	// whose lock file could come or go while a test checksums .git.
	os.Setenv("GIT_CONFIG_COUNT", "1")
	os.Setenv("GIT_CONFIG_KEY_0", "maintenance.auto")
	os.Setenv("GIT_CONFIG_VALUE_0", "false")
	os.Exit(m.Run())
}
