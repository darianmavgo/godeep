package fetch

import (
	"sync"

	"github.com/coregx/coregex"
)

var (
	adblockOnce sync.Once
	adblockRe   *coregex.Regexp
)

// IsTrackerURL reports whether rawURL matches ChromiumGo's built-in coregex
// tracker/ad domain & path filter (SIMD-accelerated, O(n) linear time).
func IsTrackerURL(rawURL string) bool {
	adblockOnce.Do(func() {
		adblockRe = coregex.MustCompile(`(?i)://([^/]*\.)?(doubleclick\.net|googlesyndication\.com|googleadservices\.com|google-analytics\.com|googletagmanager\.com|adservice\.google\.|ads\.twitter\.com|connect\.facebook\.net/[^/]+/fbevents|pixel\.advertising\.com|scorecardresearch\.com|taboola\.com|outbrain\.com|criteo\.com|hotjar\.com|segment\.io/v1/)`)
	})
	return adblockRe.MatchString(rawURL)
}
