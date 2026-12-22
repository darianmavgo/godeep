package fetch

import (
	"net/url"
	"strings"
	"sync"

	"github.com/coregx/coregex"
)

var (
	adblockOnce sync.Once
	adblockRe   *coregex.Regexp
)

// trackerHosts are analytics, ad and telemetry hosts (and their
// subdomains) that cost page loads seconds of network and JS time.
var trackerHosts = map[string]bool{
	"collector.github.com":   true,
	"googletagmanager.com":   true,
	"googletagservices.com":  true,
	"google-analytics.com":   true,
	"analytics.google.com":   true,
	"doubleclick.net":        true,
	"googlesyndication.com":  true,
	"googleadservices.com":   true,
	"connect.facebook.net":   true,
	"hotjar.com":             true,
	"static.hotjar.com":      true,
	"hotjar.io":              true,
	"cdn.segment.com":        true,
	"api.segment.io":         true,
	"clarity.ms":             true,
	"bat.bing.com":           true,
	"sentry.io":              true,
	"browser.sentry-cdn.com": true,
	"newrelic.com":           true,
	"bam.nr-data.net":        true,
	"js-agent.newrelic.com":  true,
	"fullstory.com":          true,
	"mixpanel.com":           true,
	"cdn.amplitude.com":      true,
	"api.amplitude.com":      true,
	"plausible.io":           true,
	"quantserve.com":         true,
	"scorecardresearch.com":  true,
	"ads-twitter.com":        true,
	"analytics.tiktok.com":   true,
	"pixel.advertising.com":  true,
	"taboola.com":            true,
	"outbrain.com":           true,
	"criteo.com":             true,
	"criteo.net":             true,
}

// neverBlockHosts are sign-in, video and asset hosts (and their
// subdomains) that sites need to work. A more specific trackerHosts entry
// (collector.github.com) still wins over its parent here (github.com).
var neverBlockHosts = map[string]bool{
	"accounts.google.com":   true,
	"gstatic.com":           true,
	"ssl.gstatic.com":       true,
	"www.gstatic.com":       true,
	"youtube.com":           true,
	"youtube-nocookie.com":  true,
	"googlevideo.com":       true,
	"ytimg.com":             true,
	"github.com":            true,
	"githubassets.com":      true,
	"githubusercontent.com": true,
	"wikipedia.org":         true,
	"wikimedia.org":         true,
}

// IsTrackerURL reports whether rawURL is a known tracker, ad or telemetry
// endpoint: by host (the most specific listed suffix of the host decides),
// then by ChromiumGo's coregex domain & path filter.
func IsTrackerURL(rawURL string) bool {
	if host := urlHost(rawURL); host != "" {
		for h := host; h != ""; {
			if trackerHosts[h] {
				return true
			}
			if neverBlockHosts[h] {
				return false
			}
			i := strings.IndexByte(h, '.')
			if i < 0 {
				break
			}
			h = h[i+1:]
		}
	}
	adblockOnce.Do(func() {
		adblockRe = coregex.MustCompile(`(?i)://([^/]*\.)?(adservice\.google\.|ads\.twitter\.com|segment\.io/v1/)`)
	})
	return adblockRe.MatchString(rawURL)
}

func urlHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}
