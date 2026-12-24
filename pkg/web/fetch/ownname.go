package fetch

import (
	"context"
	"net/url"
	"runtime"
	"strings"
)

// GomiumUserAgent is Gomium's own name.
const GomiumUserAgent = "Mozilla/5.0 (GoDeep; " + runtime.GOARCH + ") Gomium/0.2"

// ownNameHosts want to know which browser they talk to. Google doesn't allow
// another browser's name where people sign in:
// https://developers.googleblog.com/en/guidance-to-developers-affected-by-our-effort-to-block-less-secure-browsers-and-applications/
//
// The New York Times refuses Gomium as Chrome, and serves it under its own name.
var ownNameHosts = map[string]bool{"accounts.google.com": true, "nytimes.com": true, "www.nytimes.com": true}

func wantsOwnName(u *url.URL) bool {
	return u != nil && ownNameHosts[strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))]
}

type ownNameKey struct{}

// WithDocument is the context for the requests of the document at u and of
// the frames in it: if it wants Gomium's own name, they all have it.
func WithDocument(ctx context.Context, u *url.URL) context.Context {
	if wantsOwnName(u) {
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
	if own || wantsOwnName(u) {
		if ua != DefaultUserAgent {
			return GomiumUserAgent
		}
	}
	return ua
}
