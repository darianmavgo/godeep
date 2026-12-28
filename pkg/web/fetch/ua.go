package fetch

import (
	"strings"

	"github.com/darianmavgo/gomium/web/mode"
)

// GomiumUserAgent is Gomium's own name, that of the mode gomium162.
var GomiumUserAgent = func() string {
	m, err := mode.Builtin().Mode(mode.Today, mode.Platform())
	if err != nil {
		panic(err) // a test reads it
	}
	return m.UserAgent()
}()

// ResolveUserAgent resolves a short name (case-insensitive) to its full
// User-Agent string, or returns the trimmed custom string verbatim.
// Empty input returns "". The short names are "chrome", Chromium's own form of
// the name on this computer, "chrome-linux", and "gomium".
func ResolveUserAgent(input string) string {
	s := strings.TrimSpace(input)
	switch strings.ToLower(s) {
	case "chrome":
		return mode.Chromium().UserAgent()
	case "chrome-linux":
		if m, err := mode.Builtin().Mode(mode.Default, "linux"); err == nil {
			return m.UserAgent()
		}
	case "gomium", "gofar": // its name until 2026-12-24
		return GomiumUserAgent
	}
	return s
}
