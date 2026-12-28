package fetch

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/darianmavgo/gomium/web/mode"
)

// Identity is another browser that a tab says it is, instead of what the mode says: the
// device that the developer tools have it be.
type Identity struct {
	UserAgent string       // "": the browser's own
	Languages string       // such as "fr-FR,fr"; "": the browser's own
	Hints     *ClientHints // nil: a user agent of another's comes without hints
}

// who holds the Identity of a tab. The pages in its frames and its workers have the
// same one, so that all of them change at once. A nil one holds none.
type who struct{ is atomic.Pointer[Identity] }

func (w *who) now() *Identity {
	if w == nil {
		return nil
	}
	return w.is.Load()
}

// SetIdentity has the page a, its frames and its workers be id from now on; nil: themselves.
func (a *Asker) SetIdentity(id *Identity) {
	if a != nil && a.who != nil {
		a.who.is.Store(id)
	}
}

// IdentityOf is who the requests with ctx say they are; nil: the browser itself.
func IdentityOf(ctx context.Context) *Identity {
	if a := askerOf(ctx); a != nil {
		return a.who.now()
	}
	return nil
}

// userAgent is the name that a request with ctx is sent with.
func (f *Fetcher) userAgent(ctx context.Context) string {
	if id := IdentityOf(ctx); id != nil && id.UserAgent != "" {
		return id.UserAgent
	}
	return f.GetUserAgent()
}

// identify sets the headers of h that say who asks, where the caller hasn't.
func (f *Fetcher) identify(ctx context.Context, h http.Header, m *mode.Mode) {
	if h.Get("User-Agent") == "" {
		h.Set("User-Agent", f.userAgent(ctx))
	}
	if h.Get("Accept-Language") == "" {
		languages := m.Get("request.accept_language")
		if id := IdentityOf(ctx); id != nil && id.Languages != "" {
			languages = acceptLanguage(id.Languages)
		}
		h.Set("Accept-Language", languages)
	}
}

// acceptLanguage is the header for a list of languages (net::HttpUtil::GenerateAcceptLanguageHeader).
func acceptLanguage(list string) string {
	var out strings.Builder
	q := 10
	for one := range strings.SplitSeq(list, ",") {
		if one == "" {
			continue
		}
		if q < 10 {
			out.WriteByte(',')
		}
		if out.WriteString(one); q == 10 {
			q = 9
			continue
		}
		fmt.Fprintf(&out, ";q=0.%d", q)
		q = max(1, q-1)
	}
	return out.String()
}

// hintsOf are the client hints that go with the name ua in a request with ctx.
func hintsOf(ctx context.Context, ua string, m *mode.Mode) (ClientHints, bool) {
	if id := IdentityOf(ctx); id != nil && id.UserAgent != "" && id.UserAgent == ua {
		if id.Hints == nil {
			return ClientHints{}, false
		}
		return *id.Hints, true
	}
	return hints(ua, m)
}
