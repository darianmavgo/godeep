package content

import (
	"cmp"
	"encoding/json"
	"net/url"
	"strings"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// modeForScripts is what the page's scripts are told that comes from the
// browser's mode, as JSON for the prelude. Named is whether the page has the
// mode's own name: the version, the system and the hints go only with that.
func (p *Page) modeForScripts() string {
	var m *mode.Mode
	ua := fetch.ResolveUserAgent("chrome")
	if p.fetcher != nil {
		m, ua = p.fetcher.Mode(), p.fetcher.GetUserAgent()
	}
	var own any
	if p.fetcher != nil && strings.HasPrefix(p.URL, "https:") {
		if h, ok := p.fetcher.OwnHints(); ok {
			own = h
		}
	}
	b, _ := json.Marshal(map[string]any{
		"own":      own,
		"named":    ua == m.UserAgent(),
		"identity": m.Under("browser_identity."),
		"hints":    m.Under("client_hints."),
		"platform": m.Get("navigator.platform"),
		"memory":   m.Int("navigator.device_memory"),
		"dnt":      m.Bool("preference.enable_do_not_track"),
		"gpc":      m.Bool("navigator.global_privacy_control"),
		"gpcOn":    p.fetcher != nil && p.fetcher.SaysPrivacyControl(),
		"quota":    m.Int("storage.quota_bytes"),
		"local":    m.Int("storage.local_megabytes"),
		"allowed":  m.Under("permission_answer."),
		"runtime":  matches(m.Get("window.chrome.runtime"), p.URL),
		"graphics": m.Under("graphics."),
		"network":  m.Under("network_quality."),
	})
	return string(b)
}

// matches reports whether address is of one of the match patterns of extensions
// (extensions/common/url_pattern.cc): scheme://host/path, with stars.
func matches(patterns, address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	for _, p := range strings.Fields(patterns) {
		scheme, rest, _ := strings.Cut(p, "://")
		host, path, ok := strings.Cut(rest, "/")
		if !ok || scheme != u.Scheme && !(scheme == "*" && (u.Scheme == "http" || u.Scheme == "https")) {
			continue
		}
		name := u.Hostname()
		if over, some := strings.CutPrefix(host, "*."); host != "*" && host != name && !(some && (name == over || strings.HasSuffix(name, "."+over))) {
			continue
		}
		if starred("/"+path, cmp.Or(u.EscapedPath(), "/")+query(u)) {
			return true
		}
	}
	return false
}

func query(u *url.URL) string {
	if u.RawQuery == "" {
		return ""
	}
	return "?" + u.RawQuery
}

// starred reports whether s is pattern, where each * is any text.
func starred(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	s, ok := strings.CutPrefix(s, parts[0])
	if !ok || len(parts) == 1 {
		return ok && s == ""
	}
	last := len(parts) - 1
	for _, p := range parts[1:last] {
		_, s, ok = strings.Cut(s, p)
		if !ok {
			return false
		}
	}
	return strings.HasSuffix(s, parts[last])
}
