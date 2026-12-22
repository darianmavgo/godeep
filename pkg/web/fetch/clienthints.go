package fetch

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// ChromeNavAccept is the Accept header Chromium sends on document navigations.
const ChromeNavAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"

// ClientHints are the low-entropy User-Agent Client Hints a Chromium browser
// sends on every request to a secure origin.
type ClientHints struct {
	UA       string // Sec-Ch-Ua
	Mobile   string // Sec-Ch-Ua-Mobile
	Platform string // Sec-Ch-Ua-Platform
}

var (
	chromeMajorRe = regexp.MustCompile(`(?:Chrome|CriOS)/(\d+)`)
	edgeMajorRe   = regexp.MustCompile(`Edg(?:A|iOS)?/(\d+)`)
)

// ClientHintsFor returns the Sec-Ch-Ua* headers that match ua, with ok false
// for browsers that do not send client hints (Safari, Firefox, iOS browsers,
// custom strings). The brand list follows Chromium's GREASE algorithm
// (components/embedder_support/user_agent_utils.cc), seeded by the major
// version, so it is byte-identical to what that Chrome release sends.
func ClientHintsFor(ua string) (ClientHints, bool) {
	ua = strings.TrimSpace(ua)
	if ua == "" || strings.Contains(ua, "Firefox/") || strings.Contains(ua, "CriOS/") ||
		strings.Contains(ua, "EdgiOS/") || strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad") {
		return ClientHints{}, false
	}
	m := chromeMajorRe.FindStringSubmatch(ua)
	if m == nil {
		return ClientHints{}, false
	}
	major, err := strconv.Atoi(m[1])
	if err != nil || major <= 0 {
		return ClientHints{}, false
	}
	brand := "Google Chrome"
	brandMajor := major
	if e := edgeMajorRe.FindStringSubmatch(ua); e != nil {
		brand = "Microsoft Edge"
		if v, err := strconv.Atoi(e[1]); err == nil {
			brandMajor = v
		}
	} else if strings.Contains(ua, "Chromium/") || strings.Contains(ua, "HeadlessChrome/") {
		brand = ""
	}
	return ClientHints{
		UA:       chromiumBrandList(major, brand, brandMajor),
		Mobile:   mobileHint(ua),
		Platform: strconv.Quote(platformHint(ua)),
	}, true
}

// chromiumBrandList reproduces Chromium's GenerateBrandVersionList for the
// major-version seed: a GREASE brand, "Chromium" and the product brand
// (omitted for plain Chromium builds), in the seed's permutation.
func chromiumBrandList(seed int, brand string, brandMajor int) string {
	greaseyChars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	greasedVersions := []string{"8", "99", "24"}
	grease := `"Not` + greaseyChars[seed%len(greaseyChars)] + "A" + greaseyChars[(seed+1)%len(greaseyChars)] +
		`Brand";v="` + greasedVersions[seed%len(greasedVersions)] + `"`
	chromium := `"Chromium";v="` + strconv.Itoa(seed) + `"`
	if brand == "" {
		order := [][2]int{{0, 1}, {1, 0}}[seed%2]
		out := make([]string, 2)
		out[order[0]] = grease
		out[order[1]] = chromium
		return strings.Join(out, ", ")
	}
	product := `"` + brand + `";v="` + strconv.Itoa(brandMajor) + `"`
	orders := [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	order := orders[seed%len(orders)]
	out := make([]string, 3)
	out[order[0]] = grease
	out[order[1]] = chromium
	out[order[2]] = product
	return strings.Join(out, ", ")
}

func mobileHint(ua string) string {
	if strings.Contains(ua, "Android") && strings.Contains(ua, "Mobile") {
		return "?1"
	}
	return "?0"
}

func platformHint(ua string) string {
	switch {
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "CrOS"):
		return "Chrome OS"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Macintosh"), strings.Contains(ua, "Mac OS X"):
		return "macOS"
	case strings.Contains(ua, "Linux"), strings.Contains(ua, "X11"):
		return "Linux"
	}
	return "Unknown"
}

// applyClientHints sets or removes the Sec-Ch-Ua* headers on h so they agree
// with the User-Agent in h: a Chromium UA gets its own brand list on secure
// origins, any other UA (or plain http) gets none, even if a caller set them.
func applyClientHints(h http.Header, secure bool) {
	ch, ok := ClientHintsFor(h.Get("User-Agent"))
	if !ok || !secure {
		h.Del("Sec-Ch-Ua")
		h.Del("Sec-Ch-Ua-Mobile")
		h.Del("Sec-Ch-Ua-Platform")
		return
	}
	h.Set("Sec-Ch-Ua", ch.UA)
	h.Set("Sec-Ch-Ua-Mobile", ch.Mobile)
	h.Set("Sec-Ch-Ua-Platform", ch.Platform)
}

// applyNavigationHeaders stamps the headers Chromium sends on a document
// navigation the user started (typed URL, link, form) when the caller did not
// set them: Accept, Upgrade-Insecure-Requests, Sec-Fetch-* and Priority.
func applyNavigationHeaders(h http.Header, dest string, initiatorSite string, userActivated bool) {
	if h.Get("Accept") == "" {
		h.Set("Accept", ChromeNavAccept)
	}
	h.Set("Upgrade-Insecure-Requests", "1")
	if dest == "" {
		dest = "document"
	}
	h.Set("Sec-Fetch-Mode", "navigate")
	h.Set("Sec-Fetch-Dest", dest)
	if initiatorSite == "" {
		initiatorSite = "none"
	}
	h.Set("Sec-Fetch-Site", initiatorSite)
	if userActivated {
		h.Set("Sec-Fetch-User", "?1")
	} else {
		h.Del("Sec-Fetch-User")
	}
	if h.Get("Priority") == "" && dest == "document" {
		h.Set("Priority", "u=0, i")
	}
}
