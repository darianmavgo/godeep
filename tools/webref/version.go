package webref

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/darianmavgo/gomium/web/mode"
)

// ChromiumVersion is the one version that comparisons are made with if no other
// mode is asked for: a build of the Chromium project's own source, which is not
// Google Chrome. Other versions do some things differently
// (docs/os/BrowserModes.md).
const ChromiumVersion = "162.0.8227.0"

// CheckChrome reports whether the program at path is of ChromiumVersion.
func CheckChrome(path string) error { return checkVersion(path, ChromiumVersion) }

func checkVersion(path, want string) error {
	v, err := versionOf(path)
	if err != nil {
		return fmt.Errorf("webref: which version %s is: %w", path, err)
	}
	if v != want {
		return fmt.Errorf("webref: %s is %s, and comparisons are with %s", path, v, want)
	}
	return nil
}

// FindFor locates the browser that Gomium in mode m is compared with, of the
// mode's version and no other: a build of Chromium, or Google Chrome for a mode
// of that brand.
func FindFor(m *mode.Mode) (string, error) {
	version := m.Get("compared_with.source")
	if m.Get("browser_identity.brand") == "Google Chrome" && m.Get("browser_identity.version") == version {
		return findOf(googleChrome(version), version)
	}
	return findOf(nil, version)
}

// googleChrome is where Google Chrome can be: first a copy kept for tests, which
// Chrome's updates leave alone, then the installed one.
func googleChrome(version string) (out []string) {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, "Documents", "chrome-for-tests", version, "chrome.exe"))
	}
	for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
		if root := os.Getenv(env); root != "" {
			out = append(out, filepath.Join(root, `Google\Chrome\Application\chrome.exe`))
		}
	}
	return append(out, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "google-chrome", "google-chrome-stable")
}
