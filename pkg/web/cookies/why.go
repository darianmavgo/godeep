package cookies

import (
	"cmp"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Asked is a request as it matters to the cookies that go with it: what
// CookiesInPartition is given.
type Asked struct {
	URL       *url.URL
	Partition string // a PartitionKey
	SameSite  bool
	TopLevel  bool // a navigation of the tab
	Method    string
	Before    time.Time // if set, only cookies that were there by then count
}

// Considered is a cookie of the site that a request goes to.
type Considered struct {
	Kept
	Why []string // it stays behind, by the protocol's CookieBlockedReason; none: it goes
}

// Refused is a line of Set-Cookie that isn't kept.
type Refused struct {
	Line   string
	Cookie *Kept    // nil if the line has none that could be
	Why    []string // by the protocol's SetCookieBlockedReason
}

// TopSite is the site in the address bar that a PartitionKey has, and whether another
// one comes between.
func TopSite(partition string) (site string, cross bool) {
	return strings.TrimSuffix(unlimited(partition), crossSite), fromOtherSite(partition)
}

// Consider tells for the developer tools which cookies a request takes along and why it
// leaves others of the same site behind, those first (net::CookieBase::IncludeForRequestURL).
// Nothing changes by it. elsewhere is whether the site has others in another partition.
func (j *CookieJar) Consider(r Asked) (all []Considered, elsewhere bool) {
	if j == nil || r.URL == nil {
		return nil, false
	}
	host := canonicalHost(r.URL.Hostname())
	of := RegistrableDomain(host)
	j.mu.RLock()
	defer j.mu.RUnlock()
	now, refused := j.now(), j.refusesLocked(r.Partition)
	laxPost := time.Duration(j.mode.Int("cookies.lax_post_seconds")) * time.Second
	safe := r.TopLevel && isSafeMethod(r.Method)
	other := !r.SameSite || fromOtherSite(r.Partition)
	var those []*storedCookie
	for _, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) || RegistrableDomain(c.Domain) != of || !r.Before.IsZero() && c.Created.After(r.Before) {
			continue
		}
		if c.PartitionKey != "" && c.PartitionKey != unlimited(r.Partition) {
			elsewhere = true
			continue
		}
		those = append(those, c)
	}
	slices.SortFunc(those, inOrder)
	var goes []Considered
	for _, c := range those {
		var why []string
		add := func(is bool, reason string) {
			if is {
				why = append(why, reason)
			}
		}
		add(c.Secure && !Trusted(r.URL), "SecureOnly")
		add(!pathMatches(cmp.Or(r.URL.Path, "/"), c.Path), "NotOnPath")
		add(c.HostOnly && host != c.Domain || !domainMatches(host, c.Domain), "DomainMismatch")
		if other {
			across := safe && !fromOtherSite(r.Partition)
			switch c.SameSite {
			case http.SameSiteStrictMode:
				add(true, "SchemefulSameSiteStrict")
			case http.SameSiteLaxMode:
				add(!across, "SchemefulSameSiteLax")
			case http.SameSiteNoneMode:
				add(!c.Secure, "SameSiteNoneInsecure")
			default:
				add(!across && (fromOtherSite(r.Partition) || !r.TopLevel || now.Sub(c.Created) >= laxPost), "SchemefulSameSiteUnspecifiedTreatedAsLax")
			}
		}
		add(refused && c.PartitionKey == "", "UserPreferences")
		if k := (Considered{c.kept(), why}); why == nil {
			goes = append(goes, k)
		} else {
			all = append(all, k)
		}
	}
	return append(all, goes...), elsewhere
}

// inOrder is the order in which cookies are sent (RFC 6265 §5.4).
func inOrder(a, b *storedCookie) int {
	return cmp.Or(len(b.Path)-len(a.Path), a.Created.Compare(b.Created), cmp.Compare(a.made, b.made), strings.Compare(a.Name, b.Name))
}

// Refuses tells for the developer tools which cookies of an answer to r with the headers
// h can't be kept, each with all that is wrong with it. Ask before they are stored;
// nothing changes by it.
func (j *CookieJar) Refuses(r Asked, h http.Header) (out []Refused) {
	if j == nil || r.URL == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	for _, line := range h["Set-Cookie"] {
		if k, why := j.refusesLine(r, h, line); len(why) > 0 {
			out = append(out, Refused{line, k, why})
		}
	}
	return out
}

func (j *CookieJar) refusesLine(r Asked, h http.Header, line string) (*Kept, []string) {
	l := FromHeader(http.Header{"Set-Cookie": {line}, "Date": h["Date"]})
	if len(l) == 0 {
		if why := unreadable(line); why != "" {
			return nil, []string{why}
		}
		return nil, nil
	}
	c := l[0]
	host := canonicalHost(r.URL.Hostname())
	var why []string
	never := false // there can't be such a cookie, wherever it comes from
	k := &Kept{Name: c.Name, Value: c.Value, Domain: host, Secure: c.Secure, HttpOnly: c.HttpOnly, SameSite: c.SameSite, Priority: priorityOf(c)}
	if d := strings.TrimPrefix(strings.ToLower(trim(c.Domain)), "."); d != "" {
		switch {
		case !domainMatches(host, d) || publicSuffix(d) && d != host:
			why, never = append(why, "InvalidDomain"), true
		case !publicSuffix(d) && net.ParseIP(d) == nil:
			k.Domain = "." + d
		}
	}
	switch prefix := prefixOf(c.Name); {
	case prefix != "" && !c.Secure, strings.HasPrefix(prefix, "__host-") && (c.Domain != "" || trim(c.Path) != "/"), strings.HasSuffix(prefix, "http-") && !c.HttpOnly:
		why, never = append(why, "InvalidPrefix"), true
	}
	if never {
		return nil, why
	}
	if c.Partitioned && (!c.Secure || r.Partition == "") {
		return nil, nil // the protocol has no word for it
	}
	if k.Path = trim(c.Path); !strings.HasPrefix(k.Path, "/") {
		k.Path = defaultCookiePath(r.URL.Path)
	}
	if c.Partitioned {
		k.TopSite, k.CrossSite = TopSite(r.Partition)
	}
	now := j.now()
	from := sourceOf(r.URL, false, now)
	k.SourceScheme, k.SourcePort = from.scheme, from.port
	if c.Secure {
		k.SourceScheme = 2
	}
	switch {
	case c.MaxAge < 0:
		k.Expires = time.Unix(0, 0)
	case c.MaxAge > 0:
		k.Expires = now.Add(time.Duration(c.MaxAge) * time.Second)
	default:
		k.Expires = c.Expires
	}
	if last := now.AddDate(0, 0, j.mode.Int("cookies.longest_days")); k.Expires.After(last) {
		k.Expires = last
	}

	if !c.Partitioned && j.refusesLocked(r.Partition) {
		return k, []string{"UserPreferences"}
	}
	if c.Secure && !Trusted(r.URL) {
		why = append(why, "SecureOnly")
	}
	if fromOtherSite(r.Partition) {
		switch c.SameSite {
		case http.SameSiteStrictMode:
			why = append(why, "SchemefulSameSiteStrict")
		case http.SameSiteLaxMode:
			why = append(why, "SchemefulSameSiteLax")
		case http.SameSiteNoneMode:
		default:
			why = append(why, "SchemefulSameSiteUnspecifiedTreatedAsLax")
		}
	}
	if !c.Secure && c.SameSite == http.SameSiteNoneMode {
		why = append(why, "SameSiteNoneInsecure")
	}
	if !Trusted(r.URL) {
		domain := strings.TrimPrefix(k.Domain, ".")
		for _, o := range j.cookies {
			if o.Secure && o.Name == c.Name && (domainMatches(domain, o.Domain) || domainMatches(o.Domain, domain)) && pathMatches(k.Path, o.Path) {
				why = append(why, "OverwriteSecure")
				break
			}
		}
	}
	return k, why
}

// unreadable is why Parse finds no cookie in line; "" if the protocol has no word for it.
func unreadable(line string) string {
	for i := 0; i < len(line); i++ {
		if c := line[i]; c < ' ' && c != '\t' || c == 0x7f {
			return "DisallowedCharacter"
		}
	}
	first, rest, _ := strings.Cut(line, ";")
	name, value, named := strings.Cut(first, "=")
	if !named {
		name, value = "", first
	}
	name, value = trim(name), trim(value)
	switch {
	case name == "" && value == "":
		return "NoCookieContent"
	case len(name)+len(value) > maxCookie:
		return "NameValuePairExceedsMaxSize"
	case strings.Contains(name+value+rest, "\t"):
		return "DisallowedCharacter"
	case name == "" && prefixOf(value) != "":
		return "InvalidPrefix"
	}
	return ""
}
