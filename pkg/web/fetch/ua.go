package fetch

import "strings"

// SafariUserAgent is the default browser User-Agent string used by
// ChromiumGo's interactive engine when no custom User-Agent is configured.
const SafariUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"

// ChromiumGoUserAgent is the ChromiumGo-branded User-Agent preset.
const ChromiumGoUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) ChromiumGo/0.1"

// UserAgentPreset is a named, well-known User-Agent string that users can
// select by short ID (e.g. "chrome", "safari", "firefox", "iphone").
type UserAgentPreset struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

var builtinUserAgentPresets = []UserAgentPreset{
	{
		ID:    "safari",
		Label: "Safari (macOS, Default)",
		Value: SafariUserAgent,
	},
	{
		ID:    "gofar",
		Label: "GoFar",
		Value: GoFarUserAgent,
	},
	{
		ID:    "chromiumgo",
		Label: "ChromiumGo",
		Value: ChromiumGoUserAgent,
	},
	{
		ID:    "chrome",
		Label: "Chrome (macOS)",
		Value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
	},
	{
		ID:    "chrome-linux",
		Label: "Chrome (Linux)",
		Value: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36",
	},
	{
		ID:    "firefox",
		Label: "Firefox (macOS)",
		Value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0",
	},
	{
		ID:    "iphone",
		Label: "Safari (iPhone)",
		Value: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
	},
}

// UserAgentPresets returns a copy of the built-in User-Agent presets.
func UserAgentPresets() []UserAgentPreset {
	out := make([]UserAgentPreset, len(builtinUserAgentPresets))
	copy(out, builtinUserAgentPresets)
	return out
}

// ResolveUserAgent resolves a preset name (case-insensitive) to its full
// User-Agent string, or returns the trimmed custom string verbatim.
// Empty input returns "".
func ResolveUserAgent(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	switch lower {
	case "default":
		return SafariUserAgent
	case "minimal":
		return DefaultUserAgent
	case "chrome-mac", "chrome-macos":
		lower = "chrome"
	case "mobile", "ios":
		lower = "iphone"
	}
	for _, p := range builtinUserAgentPresets {
		if p.ID == lower {
			return p.Value
		}
	}
	return s
}

// PresetForUserAgent returns the built-in preset whose Value matches ua.
func PresetForUserAgent(ua string) (UserAgentPreset, bool) {
	s := strings.TrimSpace(ua)
	for _, p := range builtinUserAgentPresets {
		if p.Value == s {
			return p, true
		}
	}
	return UserAgentPreset{}, false
}
