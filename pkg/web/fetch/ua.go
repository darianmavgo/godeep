package fetch

import "strings"

// userAgents are the names that go by a short one: Chromium's own form of the
// name, on this Mac and on Linux, and Gomium's.
var userAgents = map[string]string{
	"chrome":       "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
	"chrome-linux": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
	"gomium":       GomiumUserAgent,
	"gofar":        GomiumUserAgent, // its name until 2026-12-24
}

// ResolveUserAgent resolves a short name (case-insensitive) to its full
// User-Agent string, or returns the trimmed custom string verbatim.
// Empty input returns "".
func ResolveUserAgent(input string) string {
	s := strings.TrimSpace(input)
	if ua, ok := userAgents[strings.ToLower(s)]; ok {
		return ua
	}
	return s
}
