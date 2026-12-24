package webref

import "fmt"

// ChromiumVersion is the one version that comparisons are made with: a build of
// the Chromium project's own source, which is not Google Chrome. Other versions
// do some things differently (docs/os/BrowserModes.md).
const ChromiumVersion = "162.0.8227.0"

// CheckChrome reports whether the program at path is of ChromiumVersion.
func CheckChrome(path string) error {
	v, err := versionOf(path)
	if err != nil {
		return fmt.Errorf("webref: which version %s is: %w", path, err)
	}
	if v != ChromiumVersion {
		return fmt.Errorf("webref: %s is %s, and comparisons are with Chromium %s", path, v, ChromiumVersion)
	}
	return nil
}
