package webref

import (
	"fmt"
	"os"
	"path/filepath"

	"godeep/pkg/web/mode"
)

// ChromeVersion is the one version that comparisons are made with: that of the
// mode Gomium starts in. A newer Chrome does some things differently, and
// Chrome updates itself.
func ChromeVersion() string { return mode.Chromium().Get("identity.version") }

// keptChrome is where a copy of that version is kept for tests; Chrome's
// updates leave it alone (docs/os/BrowserModes.md).
func keptChrome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	name := "chrome"
	if filepath.Separator == '\\' {
		name = "chrome.exe"
	}
	return filepath.Join(home, "Documents", "chrome-for-tests", ChromeVersion(), name)
}

// CheckChrome reports whether the program at path is of ChromeVersion.
func CheckChrome(path string) error {
	v, err := versionOf(path)
	if err != nil {
		return fmt.Errorf("webref: which version %s is: %w", path, err)
	}
	if want := ChromeVersion(); v != want {
		return fmt.Errorf("webref: %s is %s, and comparisons are with %s", path, v, want)
	}
	return nil
}
