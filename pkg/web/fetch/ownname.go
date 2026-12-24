package fetch

import (
	"context"
	"net/url"
	"runtime"
	"slices"
	"strings"
)

// GomiumUserAgent is Gomium's own name.
const GomiumUserAgent = "Mozilla/5.0 (GoDeep; " + runtime.GOARCH + ") Gomium/0.2"

// ownNameHosts want to know which browser they talk to, in every mode. Google
// doesn't allow another browser's name where people sign in:
// https://developers.googleblog.com/en/guidance-to-developers-affected-by-our-effort-to-block-less-secure-browsers-and-applications/
//
// A mode can name others (identity.more_own_name_hosts).
var ownNameHosts = map[string]bool{"accounts.google.com": true}

func (f *Fetcher) wantsOwnName(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return ownNameHosts[host] || slices.Contains(strings.Fields(f.Mode().Get("identity.more_own_name_hosts")), host)
}

type ownNameKey struct{}

// WithDocument is the context for the requests of the document at u and of
// the frames in it: if it wants Gomium's own name, they all have it.
func (f *Fetcher) WithDocument(ctx context.Context, u *url.URL) context.Context {
	if f.wantsOwnName(u) {
		return context.WithValue(ctx, ownNameKey{}, true)
	}
	return ctx
}

// UserAgentFor is the name that a request for u has, and with a nil u the one
// that the scripts of the document of ctx (WithDocument) read. It is another
// browser's only if that was chosen, and never where Gomium's own is wanted.
func (f *Fetcher) UserAgentFor(ctx context.Context, u *url.URL) string {
	ua := f.GetUserAgent()
	own, _ := ctx.Value(ownNameKey{}).(bool)
	if own || f.wantsOwnName(u) {
		if ua != DefaultUserAgent {
			return GomiumUserAgent
		}
	}
	return ua
}
