package content

import (
	"context"
	"fmt"
)

// navigator.credentials with passwords (Credential Management): the page asks
// for a login instead of having its form filled in. js/prelude/32_credentials.js
// has the classes and the errors.

// SiteLogins are Passwords for pages that ask by themselves. As in Chromium a
// page can get a password here before anybody has touched it, if the person has
// allowed automatic sign-in.
type SiteLogins interface {
	Passwords
	// Login is one for the page's origin, or nil. mediation is "silent",
	// "optional" or "required". It waits for the person if it has to ask.
	Login(ctx context.Context, origin, mediation string) *Login
	// Keep saves one that the page has made.
	Keep(origin string, l Login)
	// SignedOut has the origin's logins given out only when the person picks one.
	SignedOut(origin string)
}

// credentialHost serves the scripts.
func (p *Page) credentialHost(a []any) any {
	if len(a) > 0 && a[0] == "passkey" {
		return p.passkeyHost(a[1:])
	}
	keeper, ok := p.passwords.(SiteLogins)
	if !ok || len(a) == 0 {
		return "none"
	}
	if a[0] == "out" { // from a frame of another site too
		if !p.mayFill() || !p.secure {
			return ""
		}
		keeper.SignedOut(p.origin)
		return ""
	}
	if !p.mayFill() || !p.secure || p.foreign() {
		return "refused"
	}
	origin := p.origin
	switch {
	case a[0] == "get" && len(a) > 2:
		id, mediation := toIntAny(a[1]), fmt.Sprint(a[2])
		p.spawn(func(ctx context.Context) {
			l := keeper.Login(ctx, origin, mediation)
			p.post(func() {
				if l == nil {
					_, _ = p.Runtime.Call("__credentialGot", id)
					return
				}
				_, _ = p.Runtime.Call("__credentialGot", id, l.Username, l.Password)
			})
		})
	case a[0] == "store" && len(a) > 2:
		p.logins.last = nil // its form needs no question any more
		keeper.Keep(origin, Login{Username: fmt.Sprint(a[1]), Password: fmt.Sprint(a[2])})
	}
	return ""
}
