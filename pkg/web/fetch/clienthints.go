package fetch

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"godeep/pkg/web/mode"
)

// ChromeNavAccept is the Accept header of document navigations in the mode chromium162:
// Chromium's without image/jxl (shown).
const ChromeNavAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"

// ClientHints are the User-Agent Client Hints a Chromium browser sends to a
// secure origin: the three low-entropy hints on every request, plus the
// high-entropy hints when opted in via Accept-CH / Critical-CH.
type ClientHints struct {
	UA              string // Sec-Ch-Ua
	Mobile          string // Sec-Ch-Ua-Mobile
	Platform        string // Sec-Ch-Ua-Platform
	Arch            string // Sec-Ch-Ua-Arch
	Bitness         string // Sec-Ch-Ua-Bitness
	FormFactors     string // Sec-Ch-Ua-Form-Factors
	FullVersion     string // Sec-Ch-Ua-Full-Version
	FullVersionList string // Sec-Ch-Ua-Full-Version-List
	Model           string // Sec-Ch-Ua-Model
	PlatformVersion string // Sec-Ch-Ua-Platform-Version
	WoW64           string // Sec-Ch-Ua-WoW64
}

var (
	chromeFullRe = regexp.MustCompile(`(?:Chrome|CriOS)/(\d+(?:\.\d+)*)`)
	edgeFullRe   = regexp.MustCompile(`Edg(?:A|iOS)?/(\d+(?:\.\d+)*)`)
)

// allClientHintHeaders lists every Sec-Ch-Ua* header managed by applyClientHints
// so non-Chromium UAs or plain HTTP never leak stale values.
var allClientHintHeaders = []string{
	"Sec-Ch-Ua",
	"Sec-Ch-Ua-Mobile",
	"Sec-Ch-Ua-Platform",
	"Sec-Ch-Ua-Arch",
	"Sec-Ch-Ua-Bitness",
	"Sec-Ch-Ua-Form-Factors",
	"Sec-Ch-Ua-Full-Version",
	"Sec-Ch-Ua-Full-Version-List",
	"Sec-Ch-Ua-Model",
	"Sec-Ch-Ua-Platform-Version",
	"Sec-Ch-Ua-WoW64",
}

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
	m := chromeFullRe.FindStringSubmatch(ua)
	if m == nil {
		return ClientHints{}, false
	}
	chromeFull := normalizeFullVersion(m[1])
	majorStr, _, _ := strings.Cut(chromeFull, ".")
	major, err := strconv.Atoi(majorStr)
	if err != nil || major <= 0 {
		return ClientHints{}, false
	}
	brand := "Google Chrome"
	brandMajor := major
	brandFull := chromeFull
	if e := edgeFullRe.FindStringSubmatch(ua); e != nil {
		brand = "Microsoft Edge"
		brandFull = normalizeFullVersion(e[1])
		bMajStr, _, _ := strings.Cut(brandFull, ".")
		if v, err := strconv.Atoi(bMajStr); err == nil && v > 0 {
			brandMajor = v
		}
	} else if strings.Contains(ua, "Chromium/") || strings.Contains(ua, "HeadlessChrome/") {
		brand = ""
	}
	plat := platformHint(ua)
	return ClientHints{
		UA:              chromiumBrandList(major, brand, strconv.Itoa(major), strconv.Itoa(brandMajor), false),
		Mobile:          mobileHint(ua),
		Platform:        strconv.Quote(plat),
		Arch:            strconv.Quote(archHint(ua, plat)),
		Bitness:         strconv.Quote(bitnessHint(plat)),
		FormFactors:     strconv.Quote(formFactorHint(ua)),
		FullVersion:     strconv.Quote(brandFull),
		FullVersionList: chromiumBrandList(major, brand, chromeFull, brandFull, true),
		Model:           strconv.Quote(modelHint(ua, plat)),
		PlatformVersion: strconv.Quote(platformVersionHint(plat)),
		WoW64:           "?0",
	}, true
}

func normalizeFullVersion(v string) string {
	parts := strings.Split(v, ".")
	for len(parts) < 4 {
		parts = append(parts, "0")
	}
	return strings.Join(parts[:4], ".")
}

// chromiumBrandList reproduces Chromium's GenerateBrandVersionList for the
// major-version seed: a GREASE brand, "Chromium" and the product brand
// (omitted for plain Chromium builds), in the seed's permutation.
func chromiumBrandList(seed int, brand, chromiumVer, brandVer string, full bool) string {
	greaseyChars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	greasedVersions := []string{"8", "99", "24"}
	greaseVer := greasedVersions[seed%len(greasedVersions)]
	if full {
		greaseVer += ".0.0.0"
	}
	grease := `"Not` + greaseyChars[seed%len(greaseyChars)] + "A" + greaseyChars[(seed+1)%len(greaseyChars)] +
		`Brand";v="` + greaseVer + `"`
	chromium := `"Chromium";v="` + chromiumVer + `"`
	if brand == "" {
		order := [][2]int{{0, 1}, {1, 0}}[seed%2]
		out := make([]string, 2)
		out[order[0]] = grease
		out[order[1]] = chromium
		return strings.Join(out, ", ")
	}
	product := `"` + brand + `";v="` + brandVer + `"`
	orders := [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	order := orders[seed%len(orders)]
	out := make([]string, 3)
	out[order[0]] = grease
	out[order[1]] = chromium
	out[order[2]] = product
	return strings.Join(out, ", ")
}

func archHint(ua, plat string) string {
	switch plat {
	case "macOS":
		return "arm"
	case "Windows", "Linux", "Chrome OS":
		return "x86"
	default:
		return ""
	}
}

func bitnessHint(plat string) string {
	switch plat {
	case "macOS", "Windows", "Linux", "Chrome OS":
		return "64"
	default:
		return ""
	}
}

func formFactorHint(ua string) string {
	if strings.Contains(ua, "Android") && strings.Contains(ua, "Mobile") {
		return "Mobile"
	}
	return "Desktop"
}

func modelHint(ua, plat string) string {
	return ""
}

func platformVersionHint(plat string) string {
	switch plat {
	case "macOS":
		return "15.0.0"
	case "Windows":
		return "15.0.0"
	case "Linux":
		return "6.8.0"
	case "Android":
		return "14.0.0"
	case "Chrome OS":
		return "15917.0.0"
	default:
		return ""
	}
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
// with the User-Agent in h: a Chromium UA gets its own low-entropy brand list
// plus any origin-accepted high-entropy hints on secure origins; any other UA
// (or plain http) gets none, even if a caller set them.
func applyClientHints(h http.Header, secure bool, m *mode.Mode, accepted ...map[string]struct{}) {
	ch, ok := hints(h.Get("User-Agent"), m)
	if !ok || !secure {
		for _, name := range allClientHintHeaders {
			h.Del(name)
		}
		return
	}
	h.Set("Sec-Ch-Ua", ch.UA)
	h.Set("Sec-Ch-Ua-Mobile", ch.Mobile)
	h.Set("Sec-Ch-Ua-Platform", ch.Platform)
	var optIn map[string]struct{}
	if len(accepted) > 0 {
		optIn = accepted[0]
	}
	applyHighEntropyHint := func(token, headerName, val string) {
		if optIn != nil {
			if _, want := optIn[token]; want {
				h.Set(headerName, val)
				return
			}
		}
		h.Del(headerName)
	}
	applyHighEntropyHint("sec-ch-ua-arch", "Sec-Ch-Ua-Arch", ch.Arch)
	applyHighEntropyHint("sec-ch-ua-bitness", "Sec-Ch-Ua-Bitness", ch.Bitness)
	applyHighEntropyHint("sec-ch-ua-form-factors", "Sec-Ch-Ua-Form-Factors", ch.FormFactors)
	applyHighEntropyHint("sec-ch-ua-full-version", "Sec-Ch-Ua-Full-Version", ch.FullVersion)
	applyHighEntropyHint("sec-ch-ua-full-version-list", "Sec-Ch-Ua-Full-Version-List", ch.FullVersionList)
	applyHighEntropyHint("sec-ch-ua-model", "Sec-Ch-Ua-Model", ch.Model)
	applyHighEntropyHint("sec-ch-ua-platform-version", "Sec-Ch-Ua-Platform-Version", ch.PlatformVersion)
	applyHighEntropyHint("sec-ch-ua-wow64", "Sec-Ch-Ua-WoW64", ch.WoW64)
}

// parseClientHintTokens parses comma-separated Accept-CH / Critical-CH header
// values into a set of lowercased, recognized Sec-CH-UA* hint names.
func parseClientHintTokens(vals []string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, raw := range vals {
		for _, tok := range strings.Split(raw, ",") {
			name := strings.ToLower(strings.TrimSpace(tok))
			switch name {
			case "sec-ch-ua",
				"sec-ch-ua-mobile",
				"sec-ch-ua-platform",
				"sec-ch-ua-arch",
				"sec-ch-ua-bitness",
				"sec-ch-ua-form-factors",
				"sec-ch-ua-full-version",
				"sec-ch-ua-full-version-list",
				"sec-ch-ua-model",
				"sec-ch-ua-platform-version",
				"sec-ch-ua-wow64":
				out[name] = struct{}{}
			}
		}
	}
	return out
}

// originKey returns the normalized scheme://host[:port] key for u, or "" if
// u isn't of a server that hints go to.
func originKey(u *url.URL) string {
	if u == nil || !trustworthy(u) || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.EqualFold(u.Scheme, "http") {
		return "http://" + strings.ToLower(u.Host)
	}
	if port := u.Port(); port != "" && port != "443" {
		return "https://" + host + ":" + port
	}
	return "https://" + host
}

// highEntropyHeaderFor maps a lowercased hint token to its canonical HTTP
// header name, returning "" for low-entropy or unrecognized tokens.
func highEntropyHeaderFor(token string) string {
	switch token {
	case "sec-ch-ua-arch":
		return "Sec-Ch-Ua-Arch"
	case "sec-ch-ua-bitness":
		return "Sec-Ch-Ua-Bitness"
	case "sec-ch-ua-form-factors":
		return "Sec-Ch-Ua-Form-Factors"
	case "sec-ch-ua-full-version":
		return "Sec-Ch-Ua-Full-Version"
	case "sec-ch-ua-full-version-list":
		return "Sec-Ch-Ua-Full-Version-List"
	case "sec-ch-ua-model":
		return "Sec-Ch-Ua-Model"
	case "sec-ch-ua-platform-version":
		return "Sec-Ch-Ua-Platform-Version"
	case "sec-ch-ua-wow64":
		return "Sec-Ch-Ua-WoW64"
	default:
		return ""
	}
}

// acceptedHintsFor returns a snapshot of the Accept-CH hint tokens recorded
// for u's secure origin, or nil if none are stored.
func (f *Fetcher) acceptedHintsFor(u *url.URL) map[string]struct{} {
	key := originKey(u)
	if f == nil || key == "" {
		return nil
	}
	f.chMu.RLock()
	stored := f.acceptCH[key]
	if len(stored) == 0 {
		f.chMu.RUnlock()
		return nil
	}
	cp := make(map[string]struct{}, len(stored))
	for k := range stored {
		cp[k] = struct{}{}
	}
	f.chMu.RUnlock()
	return cp
}

// recordAcceptCH updates f's per-origin Client Hints store from respHdr's
// Accept-CH and Critical-CH headers. It returns true when Critical-CH asked
// for a high-entropy hint that was absent on reqHdr.
func (f *Fetcher) recordAcceptCH(u *url.URL, respHdr, reqHdr http.Header) bool {
	key := originKey(u)
	if f == nil || key == "" || respHdr == nil {
		return false
	}
	acceptVals, hasAccept := respHdr[http.CanonicalHeaderKey("Accept-CH")]
	critVals, hasCrit := respHdr[http.CanonicalHeaderKey("Critical-CH")]
	if !hasAccept && !hasCrit {
		return false
	}
	var crit map[string]struct{}
	if hasCrit {
		crit = parseClientHintTokens(critVals)
	}

	f.chMu.Lock()
	var next map[string]struct{}
	if hasAccept {
		next = parseClientHintTokens(acceptVals)
	} else {
		next = make(map[string]struct{}, len(f.acceptCH[key])+len(crit))
		for k := range f.acceptCH[key] {
			next[k] = struct{}{}
		}
	}
	for k := range crit {
		next[k] = struct{}{}
	}
	if len(next) == 0 {
		delete(f.acceptCH, key)
	} else {
		if f.acceptCH == nil {
			f.acceptCH = make(map[string]map[string]struct{})
		}
		f.acceptCH[key] = next
	}
	f.chMu.Unlock()

	if !hasCrit || reqHdr == nil {
		return false
	}
	for tok := range crit {
		if hdrName := highEntropyHeaderFor(tok); hdrName != "" && reqHdr.Get(hdrName) == "" {
			return true
		}
	}
	return false
}

// applyNavigationHeaders stamps the headers Chromium sends on a document
// navigation the user started (typed URL, link, form) when the caller did not
// set them: Accept, Upgrade-Insecure-Requests, Sec-Fetch-* and Priority.
func applyNavigationHeaders(h http.Header, dest string, initiatorSite string, userActivated bool, u *url.URL, m *mode.Mode) {
	if h.Get("Accept") == "" {
		h.Set("Accept", shown(m.Get("request.accept.document")))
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
	applyPriority(h, dest, u, m)
}
