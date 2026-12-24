package fetch

import (
	"context"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/mode"
)

// GomiumUserAgent is Gomium's own name: gomium_identity.user_agent, which is the same in
// every mode.
var GomiumUserAgent = strings.ReplaceAll(mode.Chromium().Get("gomium_identity.user_agent"), "{arch}", runtime.GOARCH)

// ownNameHosts want to know which browser they talk to, in every mode. Google
// doesn't allow another browser's name where people sign in:
// https://developers.googleblog.com/en/guidance-to-developers-affected-by-our-effort-to-block-less-secure-browsers-and-applications/
//
// They are the row gomium_identity.hosts, which no mode and no edit of
// godeep.db changes. A mode can name others (gomium_identity.more_hosts).
var ownNameHosts = func() map[string]bool {
	hosts := map[string]bool{}
	for _, h := range strings.Fields(mode.Chromium().Get("gomium_identity.hosts")) {
		hosts[h] = true
	}
	return hosts
}()

func (f *Fetcher) wantsOwnName(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return ownNameHosts[host] || slices.Contains(strings.Fields(f.Mode().Get("gomium_identity.more_hosts")), host)
}

// tellsHints is whether documents of u have client hints beside Gomium's own
// name. Hosts that only a mode names have been fine without them.
func tellsHints(u *url.URL) bool {
	return u != nil && ownNameHosts[strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))]
}

type ownNameKey struct{} // its value is tellsHints

// WithDocument is the context for the requests of the document at u and of
// the frames in it: if it wants Gomium's own name, they all have it.
func (f *Fetcher) WithDocument(ctx context.Context, u *url.URL) context.Context {
	if f.wantsOwnName(u) {
		return context.WithValue(ctx, ownNameKey{}, tellsHints(u))
	}
	return ctx
}

// UserAgentFor is the name that a request for u has, and with a nil u the one
// that the scripts of the document of ctx (WithDocument) read. It is another
// browser's only if that was chosen, and never where Gomium's own is wanted.
func (f *Fetcher) UserAgentFor(ctx context.Context, u *url.URL) string {
	ua := f.GetUserAgent()
	if _, own := ctx.Value(ownNameKey{}).(bool); own || f.wantsOwnName(u) {
		if ua != DefaultUserAgent {
			return GomiumUserAgent
		}
	}
	return ua
}

// OwnHints are the client hints that go with Gomium's own name for a request
// for u, and with a nil u what the scripts of the document of ctx read. They
// say what Gomium is and no more: https://wicg.github.io/ua-client-hints/
func (f *Fetcher) OwnHints(ctx context.Context, u *url.URL) (ClientHints, bool) {
	told, _ := ctx.Value(ownNameKey{}).(bool)
	if !told && !tellsHints(u) || f.UserAgentFor(ctx, u) != GomiumUserAgent {
		return ClientHints{}, false
	}
	return ownHints(f.Mode()), true
}

func ownHints(m *mode.Mode) ClientHints {
	platform, arch := m.Get("gomium_identity.platform"), ""
	if runtime.GOOS == "godeep" {
		platform = "Unknown"
	}
	switch runtime.GOARCH {
	case "arm64":
		arch = "arm"
	case "amd64":
		arch = "x86"
	}
	return ClientHints{
		UA:              m.Get("gomium_identity.brands"),
		Mobile:          "?0",
		Platform:        strconv.Quote(platform),
		Arch:            strconv.Quote(arch),
		Bitness:         strconv.Quote(strconv.Itoa(strconv.IntSize)),
		FormFactors:     strconv.Quote("Desktop"),
		FullVersion:     strconv.Quote(m.Get("gomium_identity.full_version")),
		FullVersionList: m.Get("gomium_identity.full_version_list"),
		Model:           strconv.Quote(""),
		PlatformVersion: strconv.Quote(""),
		WoW64:           "?0",
	}
}

// ofItself lets the hints through that say what the browser is: beside its own
// name Gomium says nothing else about the computer.
func ofItself(wants func(token, feature string) bool) func(token, feature string) bool {
	return func(token, feature string) bool {
		return strings.HasPrefix(token, "sec-ch-ua") && wants(token, feature)
	}
}
