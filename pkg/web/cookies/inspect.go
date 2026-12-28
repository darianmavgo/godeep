package cookies

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// Kept is a cookie as the developer tools show and change it.
type Kept struct {
	Name, Value  string
	Domain       string // with a dot in front, unless it is only for that host
	Path         string
	Expires      time.Time // zero: with the session
	Secure       bool
	HttpOnly     bool
	SameSite     http.SameSite
	Priority     settings.CookiePriority
	SourceScheme int    // 0: not known, 1: not secure, 2: secure
	SourcePort   int    // -1: not known
	TopSite      string // of a partitioned one: the site in the address bar
	CrossSite    bool   // and whether another site comes between
}

func (k *Kept) partition() string {
	if k.TopSite != "" && k.CrossSite {
		return k.TopSite + crossSite
	}
	return k.TopSite
}

func (c *storedCookie) kept() Kept {
	k := Kept{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Expires: c.Expires, Secure: c.Secure, HttpOnly: c.HttpOnly,
		SameSite: c.SameSite, Priority: c.priority, SourceScheme: c.source.scheme, SourcePort: c.source.port,
		TopSite: strings.TrimSuffix(c.PartitionKey, crossSite), CrossSite: fromOtherSite(c.PartitionKey)}
	if !c.HostOnly {
		k.Domain = "." + k.Domain
	}
	if k.SourcePort == 0 {
		k.SourcePort = -1
	}
	return k
}

// All returns all cookies, the older first.
func (j *CookieJar) All() []Kept { return j.keptThose(func(*storedCookie) bool { return true }) }

// AllFor returns those that go to u in a page of partition, whatever they and the
// settings say of other sites.
func (j *CookieJar) AllFor(u *url.URL, partition string) []Kept {
	host := canonicalHost(u.Hostname())
	return j.keptThose(func(c *storedCookie) bool {
		return host != "" && (c.PartitionKey == "" || c.PartitionKey == unlimited(partition)) && (!c.Secure || Trusted(u)) &&
			(host == c.Domain || !c.HostOnly && domainMatches(host, c.Domain)) && pathMatches(cmp.Or(u.Path, "/"), c.Path)
	})
}

func (j *CookieJar) keptThose(is func(*storedCookie) bool) []Kept {
	if j == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	now := j.now()
	var those []*storedCookie
	for _, c := range j.cookies {
		if (!c.Persistent || c.Expires.After(now)) && is(c) {
			those = append(those, c)
		}
	}
	slices.SortFunc(those, func(a, b *storedCookie) int {
		if d := a.Created.Compare(b.Created); d != 0 {
			return d
		}
		return int(int64(a.made) - int64(b.made))
	})
	out := make([]Kept, len(those))
	for i, c := range those {
		out[i] = c.kept()
	}
	return out
}

// Keep stores k, as the developer tools do: also in place of an HttpOnly or Secure
// one, and in another site's partition. sane is false if there can't be such a
// cookie, and stored if the jar has it now, or has taken the old one away for one
// that is over.
func (j *CookieJar) Keep(k Kept) (sane, stored bool) {
	host := strings.TrimPrefix(k.Domain, ".")
	if j == nil || host == "" || trim(k.Name) != k.Name || trim(k.Value) != k.Value || !storable(k.Name, k.Value) || k.Path != "" && k.Path[0] != '/' {
		return false, false
	}
	c := &http.Cookie{Name: k.Name, Value: k.Value, Path: k.Path, Expires: k.Expires, Secure: k.Secure, HttpOnly: k.HttpOnly, SameSite: k.SameSite, Partitioned: k.TopSite != "",
		Unparsed: []string{"priority=" + map[settings.CookiePriority]string{settings.CookieLow: "low", settings.CookieHigh: "high"}[k.Priority]}}
	if k.Domain != host {
		c.Domain = host
	}
	from := source{scheme: k.SourceScheme, port: k.SourcePort, kind: 3, updated: j.now()}
	if from.port < 0 {
		from.port = 0
	}
	u := &url.URL{Scheme: "https", Host: host, Path: "/"}
	j.mu.Lock()
	defer j.mu.Unlock()
	why := j.storeLocked(u, c, false, k.partition(), &from)
	j.logStored(u, c, false, why)
	return !strings.HasPrefix(why, "INVALID_"), why == ""
}

// Drop deletes the cookies with this name and domain (as Kept has it), of this path
// unless it is "", and of this partition ("": those without one).
func (j *CookieJar) Drop(ctx context.Context, name, domain, path, topSite string, cross bool) error {
	if j == nil {
		return nil
	}
	of := Kept{TopSite: topSite, CrossSite: cross}
	partition := of.partition()
	return j.clearThose(ctx, func(c *storedCookie) bool {
		return c.Name == name && c.kept().Domain == domain && (path == "" || c.Path == path) && c.PartitionKey == partition
	})
}

// DropHost deletes the cookies that only host gets, of every partition, as Chromium does
// when all that a site keeps is cleared (cookie_deletion_info.cc).
func (j *CookieJar) DropHost(ctx context.Context, host string) error {
	if j == nil {
		return nil
	}
	host = canonicalHost(host)
	return j.clearThose(ctx, func(c *storedCookie) bool { return c.HostOnly && c.Domain == host })
}
