package content

import (
	"encoding/json"
	"strings"

	"godeep/pkg/web/fetch"
	"godeep/pkg/web/mode"
)

// modeForScripts is what the page's scripts are told that comes from the
// browser's mode, as JSON for the prelude. Named is whether the page has the
// mode's own name: the version, the system and the hints go only with that,
// and not with Gomium's own where people sign in.
func (p *Page) modeForScripts() string {
	var m *mode.Mode
	ua := fetch.ResolveUserAgent("chrome")
	if p.fetcher != nil {
		m, ua = p.fetcher.Mode(), p.fetcher.UserAgentFor(p.ctxOrBG(), nil)
	}
	var own any
	if p.fetcher != nil && strings.HasPrefix(p.URL, "https:") {
		if h, ok := p.fetcher.OwnHints(p.ctxOrBG(), nil); ok {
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
		"gpc":      m.Bool("navigator.global_privacy_control"),
		"quota":    m.Int("storage.quota_bytes"),
		"local":    m.Int("storage.local_megabytes"),
		"allowed":  m.Under("permission_answer."),
		"runtime":  m.Bool("window.chrome.runtime"),
		"graphics": m.Under("graphics."),
		"network":  m.Under("network_quality."),
	})
	return string(b)
}
