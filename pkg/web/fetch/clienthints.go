package fetch

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/mode"
)

// ChromeNavAccept is the Accept header of document navigations in the mode chromium162.
const ChromeNavAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"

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

// greaseBrand is the made-up brand of a list, which keeps servers from relying
// on what is in it.
func greaseBrand(seed int, full bool) string {
	greaseyChars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	greasedVersions := []string{"8", "99", "24"}
	ver := greasedVersions[seed%len(greasedVersions)]
	if full {
		ver += ".0.0.0"
	}
	return `"Not` + greaseyChars[seed%len(greaseyChars)] + "A" + greaseyChars[(seed+1)%len(greaseyChars)] + `Brand";v="` + ver + `"`
}

// ownBrandList is the list of a browser that isn't a Chromium.
func ownBrandList(seed int, brand, ver string, full bool) string {
	return strconv.Quote(brand) + `;v="` + ver + `", ` + greaseBrand(seed, full)
}

// chromiumBrandList reproduces Chromium's GenerateBrandVersionList for the
// major-version seed: a GREASE brand, "Chromium" and the product brand
// (omitted for plain Chromium builds), in the seed's permutation.
func chromiumBrandList(seed int, brand, chromiumVer, brandVer string, full bool) string {
	grease := greaseBrand(seed, full)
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

// applyClientHints sets or removes the client hints of h, so that they agree with
// the User-Agent in it: a Chromium one has those that wants names, to a server that
// is told how it is asked. Any other has none, even if a caller set them.
func applyClientHints(ctx context.Context, h http.Header, told bool, m *mode.Mode, wants func(token, feature string) bool, s *Screen) {
	ch, ok := hintsOf(ctx, h.Get("User-Agent"), m)
	for _, one := range allHints {
		if !ok || !told || !wants(strings.ToLower(one.name), one.feature) {
			h.Del(one.name)
		} else if v := one.value(ch, s, m); v != "" {
			h.Set(one.name, v)
		} else {
			h.Del(one.name)
		}
	}
	// Only what a document loads has it: the tools' switch isn't known to who navigates.
	if ok && told && s != nil && s.Saves && wants("save-data", "ch-save-data") {
		h.Set("Save-Data", "on")
	}
}

// parseClientHintTokens reads Accept-CH or Critical-CH: the hints in it that
// there are, in small letters. ok is false for what isn't a list of tokens.
func parseClientHintTokens(vals []string) (out map[string]struct{}, ok bool) {
	out = map[string]struct{}{}
	all := strings.Join(vals, ",")
	if strings.TrimSpace(all) == "" {
		return out, true
	}
	for _, raw := range splitOutside(all, ',') {
		tok, _, _ := strings.Cut(raw, ";")
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok == "" || strings.ContainsAny(tok, "\"() \t") || tok[0] != '*' && (tok[0] < 'a' || tok[0] > 'z') {
			return nil, false
		}
		if slices.ContainsFunc(allHints, func(h hint) bool { return strings.EqualFold(h.name, tok) }) {
			out[tok] = struct{}{}
		}
	}
	return out, true
}

// originKey returns the normalized scheme://host[:port] key for u, or "" if
// u isn't of a server that hints go to.
func originKey(u *url.URL) string {
	if u == nil || !Trustworthy(u) || u.Hostname() == "" {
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

// recordAcceptCH keeps which hints the server at u asks for with a page. It
// reports whether one of them, new to us, is one that Critical-CH says it
// can't do without.
func (f *Fetcher) recordAcceptCH(u *url.URL, respHdr http.Header) bool {
	key := originKey(u)
	asked, has := respHdr["Accept-Ch"]
	if f == nil || key == "" || !has {
		return false
	}
	next, ok := parseClientHintTokens(asked)
	if !ok {
		return false
	}
	f.chMu.Lock()
	before := f.acceptCH[key]
	if len(next) == 0 {
		delete(f.acceptCH, key)
	} else {
		if f.acceptCH == nil {
			f.acceptCH = map[string]map[string]struct{}{}
		}
		f.acceptCH[key] = next
	}
	f.chMu.Unlock()
	critical, _ := parseClientHintTokens(respHdr["Critical-Ch"])
	for token := range critical {
		_, wanted := next[token]
		_, had := before[token]
		if wanted && !had && !lowEntropy(token) {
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
		h.Set("Accept", m.Get("request.accept.document"))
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
