package fetch

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"godeep/pkg/web/mode"
)

// SetMode has f and its cookies take their values from m (nil: Chromium's),
// and gives f the name of m, which every site gets.
func (f *Fetcher) SetMode(m *mode.Mode) {
	f.uaMu.Lock()
	f.mode, f.UserAgent = m, ResolveUserAgent(m.UserAgent())
	f.uaMu.Unlock()
	f.clientMu.Lock()
	if f.Client != nil && f.Client == f.built { // its connections were made for the mode before
		f.Client = nil
	}
	jar := f.Cookies
	f.clientMu.Unlock()
	if jar != nil {
		jar.SetMode(m)
	}
}

// Mode is what SetMode was given: nil is Chromium's, and can be asked too.
func (f *Fetcher) Mode() *mode.Mode {
	if f == nil {
		return nil
	}
	f.uaMu.RLock()
	defer f.uaMu.RUnlock()
	return f.mode
}

// AcceptImage is the Accept header of a request for a picture.
func (f *Fetcher) AcceptImage() string { return shown(f.Mode().Get("request.accept.image")) }

// shown leaves out what Gomium can't show: a server would send it.
func shown(accept string) string { return strings.ReplaceAll(accept, "image/jxl,", "") }

// hints are the client hints that go with the name ua: those of the mode with
// its own name, else what the name says of itself.
func hints(ua string, m *mode.Mode) (ClientHints, bool) {
	ch, ok := ClientHintsFor(ua)
	if ua != m.UserAgent() {
		return ch, ok
	}
	full := normalizeFullVersion(m.Get("browser_identity.version"))
	major, _, _ := strings.Cut(full, ".")
	seed, _ := strconv.Atoi(major)
	brand := m.Get("browser_identity.brand")
	if ok {
		ch.UA = chromiumBrandList(seed, brand, major, major, false)
		ch.FullVersionList = chromiumBrandList(seed, brand, full, full, true)
	} else { // a name of its own: no Chromium beside it
		if brand == "" {
			return ch, false
		}
		ch = ClientHints{UA: ownBrandList(seed, brand, major, false), FullVersionList: ownBrandList(seed, brand, full, true), Mobile: "?0", FormFactors: `"Desktop"`, Model: `""`, WoW64: "?0"}
	}
	ch.FullVersion = strconv.Quote(full)
	ch.Platform = strconv.Quote(m.Get("client_hints.platform"))
	ch.PlatformVersion = strconv.Quote(m.Get("client_hints.platform_version"))
	ch.Arch = strconv.Quote(m.Get("client_hints.arch"))
	ch.Bitness = strconv.Quote(m.Get("client_hints.bitness"))
	return ch, true
}

// Trustworthy reports whether what comes from u is what was sent: it is https, or
// this computer. Only there do hints go, and may pages ask for devices.
func Trustworthy(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "http") && isLoopbackHost(u.Hostname())
}

// SecureContext reports whether a document from address, in a tab of its own, is
// what Chromium calls a secure context. A frame has to be in one as well.
func SecureContext(address string) bool {
	u, err := url.Parse(strings.TrimPrefix(address, "blob:"))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "file", "chrome", "wss":
		return true
	}
	return Trustworthy(u)
}

// applyPriority sets the Priority header of RFC 9218 for what is loaded: a
// Sec-Fetch-Dest or a Request.Priority.
// HTTP/1 has none; over https the server may still turn out to speak only that.
func applyPriority(h http.Header, dest string, u *url.URL, m *mode.Mode) {
	if h.Get("Priority") != "" {
		return
	}
	what := "fetch"
	switch dest = strings.ToLower(strings.TrimSpace(dest)); dest {
	case "document", "iframe", "style", "font", "script", "image":
		what = dest
	case "audio", "video", "track":
		what = "media"
	case "worker", "sharedworker", "serviceworker":
		what = "worker"
	case "low", "beacon", "preflight":
		what = dest
	default:
		if strings.Contains(dest, "_") {
			what = dest
		}
	}
	if v := m.Get("request.priority." + what); v != "-" && v != "" && !strings.EqualFold(u.Scheme, "http") {
		h.Set("Priority", v)
	}
}

// isWorker: a worker's own script is asked for without hints.
func isWorker(dest string) bool {
	return strings.EqualFold(dest, "worker") || strings.EqualFold(dest, "sharedworker")
}

// OwnHints are the client hints of a mode whose name isn't of a Chromium, for
// scripts; ok is false for others.
func (f *Fetcher) OwnHints() (h ClientHints, ok bool) {
	ua := f.GetUserAgent()
	if _, chromium := ClientHintsFor(ua); chromium {
		return h, false
	}
	return hints(ua, f.Mode())
}

// Prefer changes one setting of the mode, such as what the person has chosen.
// Connections stay: it is not for how requests are sent.
func (f *Fetcher) Prefer(key, value string) {
	f.uaMu.Lock()
	defer f.uaMu.Unlock()
	f.mode = f.mode.With(key, value)
}
