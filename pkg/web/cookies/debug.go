package cookies

import (
	"cmp"
	"net/http"
	"net/url"
	"strings"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// SetDebug has the jar tell l which cookies it keeps, refuses, sends and holds
// back, and why, but never a value. Nil: no more.
func (j *CookieJar) SetDebug(l *debuglog.Log) {
	if j != nil {
		j.debug.Store(l)
	}
}

func sameSiteWhy(s http.SameSite) string {
	switch s {
	case http.SameSiteStrictMode:
		return "SAMESITE_STRICT"
	case http.SameSiteLaxMode:
		return "SAMESITE_LAX"
	}
	return "SAMESITE_UNSPECIFIED_TREATED_AS_LAX"
}

func nameFor(name string) string { return cmp.Or(name, debuglog.NoName) }

func (j *CookieJar) logStored(u *url.URL, c *http.Cookie, fromJS bool, why string) {
	l := j.debug.Load()
	if l == nil || c == nil {
		return
	}
	if why == "" && (c.MaxAge < 0 || !c.Expires.IsZero() && !c.Expires.After(j.now())) {
		return // it deletes one
	}
	by, host := "server", u.Hostname()
	if fromJS { // as Chromium's log has it, which names the cookie's domain
		by = "script"
		if d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "."); d != "" && why == "" {
			host = d
		}
	}
	facts := []string{"by", by, "result", result(why, "kept", "refused"), "why", why}
	l.Add(debuglog.Cookie, nameFor(c.Name)+"; "+host, append(facts, l.Secret("cookie", c.String())...)...)
}

func result(why, yes, no string) string {
	if why == "" {
		return yes
	}
	return no
}

// logSent tells of the cookies in out, and of those that were held back
// though they are of u's site and path.
func (j *CookieJar) logSent(u *url.URL, partition, method string, out []*http.Cookie) {
	l := j.debug.Load()
	if l == nil {
		return
	}
	at := strings.ToUpper(cmp.Or(method, http.MethodGet)) + " " + debuglog.Address(u)
	sent := map[string]int{}
	for _, c := range out {
		sent[c.Name]++
		l.Add(debuglog.CookieSend, nameFor(c.Name)+"; "+at, "result", "sent")
	}
	now, host := j.now(), canonicalHost(u.Hostname())
	for _, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) || !domainMatches(host, c.Domain) || c.HostOnly && host != c.Domain || !pathMatches(cmp.Or(u.Path, "/"), c.Path) {
			continue
		}
		if sent[c.Name] > 0 {
			sent[c.Name]--
			continue
		}
		why := sameSiteWhy(c.SameSite)
		switch {
		case c.PartitionKey == "" && j.refusesLocked(partition):
			why = "USER_PREFERENCES"
		case c.Secure && !Trusted(u):
			why = "SECURE_ONLY"
		case c.PartitionKey != "" && c.PartitionKey != unlimited(partition):
			continue // of another page
		case c.SameSite == http.SameSiteNoneMode:
			why = "SAMESITE_NONE_INSECURE"
		}
		l.Add(debuglog.CookieSend, nameFor(c.Name)+"; "+at, "result", "held back", "why", why)
	}
}
