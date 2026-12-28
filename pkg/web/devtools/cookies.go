package devtools

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/cookies"
)

// The cookies: the table of the Application panel. The commands are those of Network
// (content/browser/devtools/protocol/network_handler.cc), and Storage has some of
// them for all cookies of the profile (storage_handler.cc).

func init() {
	Join("Network", func(s *Session) Part {
		c := &cookieTable{s}
		return Part{Commands: Commands{
			"getCookies":          c.some,
			"getAllCookies":       c.all,
			"setCookie":           c.set,
			"setCookies":          c.setAll,
			"deleteCookies":       c.delete,
			"clearBrowserCookies": c.clear,
		}}
	})
	Join("Storage", func(s *Session) Part {
		c := &cookieTable{s}
		return Part{Commands: Commands{"getCookies": c.all, "setCookies": c.setAll, "clearCookies": c.clear}}
	})
}

type cookieTable struct{ s *Session }

type partitionKey struct {
	TopLevelSite string `json:"topLevelSite"`
	CrossSite    bool   `json:"hasCrossSiteAncestor"`
}

type cookie struct {
	Name         string        `json:"name"`
	Value        string        `json:"value"`
	Domain       string        `json:"domain"`
	Path         string        `json:"path"`
	Expires      float64       `json:"expires"`
	Size         int           `json:"size"`
	HTTPOnly     bool          `json:"httpOnly"`
	Secure       bool          `json:"secure"`
	Session      bool          `json:"session"`
	SameSite     string        `json:"sameSite,omitempty"`
	Priority     string        `json:"priority"`
	SourceScheme string        `json:"sourceScheme"`
	SourcePort   int           `json:"sourcePort"`
	PartitionKey *partitionKey `json:"partitionKey,omitempty"`
}

var (
	sameSites     = map[http.SameSite]string{http.SameSiteStrictMode: "Strict", http.SameSiteLaxMode: "Lax", http.SameSiteNoneMode: "None"}
	priorities    = map[settings.CookiePriority]string{settings.CookieLow: "Low", settings.CookieMedium: "Medium", settings.CookieHigh: "High"}
	sourceSchemes = []string{"Unset", "NonSecure", "Secure"}
)

func shownCookie(k cookies.Kept) cookie {
	c := cookie{Name: k.Name, Value: k.Value, Domain: k.Domain, Path: k.Path, Expires: -1, Size: len(k.Name) + len(k.Value), HTTPOnly: k.HttpOnly,
		Secure: k.Secure, Session: k.Expires.IsZero(), SameSite: sameSites[k.SameSite], Priority: priorities[k.Priority], SourceScheme: "Unset", SourcePort: k.SourcePort}
	if !c.Session {
		c.Expires = float64(k.Expires.UnixMicro()) / 1e6
	}
	if k.SourceScheme > 0 && k.SourceScheme < len(sourceSchemes) {
		c.SourceScheme = sourceSchemes[k.SourceScheme]
	}
	if k.TopSite != "" {
		c.PartitionKey = &partitionKey{k.TopSite, k.CrossSite}
	}
	return c
}

func shownCookies(l []cookies.Kept) any {
	out := make([]cookie, len(l))
	for i, k := range l {
		out[i] = shownCookie(k)
	}
	return map[string]any{"cookies": out}
}

var errInternal = &Error{Code: -32603, Message: "Internal error"}

func (t *cookieTable) jar() (*cookies.CookieJar, error) {
	if t.s.page == nil || t.s.page.CookieJar() == nil {
		return nil, errInternal
	}
	return t.s.page.CookieJar(), nil
}

// jarOf is that of the browser context which the client names. A session with the browser has no
// page, and takes the first one's else.
func (t *cookieTable) jarOf(c *Call) (*cookies.CookieJar, error) {
	b := t.s.whole()
	if b == nil {
		return t.jar()
	}
	var in struct {
		Context string `json:"browserContextId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p := b.profile(in.Context)
	if p == nil {
		return nil, invalid("Failed to find browser context for id %s", in.Context)
	}
	return p.Fetcher.Cookies, nil
}

func (t *cookieTable) all(c *Call) (any, error) {
	j, err := t.jarOf(c)
	if err != nil {
		return nil, err
	}
	return shownCookies(j.All()), nil
}

// some are those that go to the addresses given, or else to all pages of the tab.
func (t *cookieTable) some(c *Call) (any, error) {
	var in struct {
		URLs *[]string `json:"urls"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	j, err := t.jar()
	if err != nil {
		return nil, err
	}
	var at []string
	if in.URLs != nil {
		at = *in.URLs
	} else {
		for _, p := range t.s.page.Tree() {
			at = append(at, p.URL)
		}
	}
	type id struct {
		name, domain, path string
		partition          partitionKey
	}
	seen := map[id]bool{}
	var out []cookies.Kept
	for _, a := range at {
		u, err := url.Parse(a)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" {
			continue
		}
		for _, k := range j.AllFor(u, t.s.page.PartitionOf(u)) {
			if i := (id{k.Name, k.Domain, k.Path, partitionKey{k.TopSite, k.CrossSite}}); !seen[i] {
				seen[i] = true
				out = append(out, k)
			}
		}
	}
	return shownCookies(out), nil
}

// cookieParam is Network.CookieParam, and what setCookie has.
type cookieParam struct {
	Name         string        `json:"name"`
	Value        string        `json:"value"`
	URL          string        `json:"url"`
	Domain       string        `json:"domain"`
	Path         string        `json:"path"`
	Secure       bool          `json:"secure"`
	HTTPOnly     bool          `json:"httpOnly"`
	SameSite     string        `json:"sameSite"`
	Expires      *float64      `json:"expires"`
	Priority     string        `json:"priority"`
	SourceScheme *string       `json:"sourceScheme"`
	SourcePort   *int          `json:"sourcePort"`
	PartitionKey *partitionKey `json:"partitionKey"`
}

// cookie is MakeCookieFromProtocolValues.
func (p *cookieParam) cookie() (k cookies.Kept, err error) {
	if p.URL == "" && p.Domain == "" {
		return k, invalid("At least one of the url or domain needs to be specified")
	}
	k = cookies.Kept{Name: p.Name, Value: p.Value, Domain: strings.ToLower(p.Domain), Path: p.Path, Secure: p.Secure, HttpOnly: p.HTTPOnly, Priority: settings.CookieMedium}
	var from *url.URL
	if p.URL != "" {
		if from, err = url.Parse(p.URL); err != nil || from.Scheme != "http" && from.Scheme != "https" {
			return k, invalid("URL must have scheme http or https")
		}
		k.Secure = k.Secure || from.Scheme == "https"
		if k.Domain == "" {
			k.Domain = strings.ToLower(from.Hostname())
		}
	}
	if p.Expires != nil && *p.Expires >= 0 {
		k.Expires = time.UnixMicro(int64(*p.Expires * 1e6))
	}
	for v, name := range sameSites {
		if name == p.SameSite {
			k.SameSite = v
		}
	}
	for v, name := range priorities {
		if name == p.Priority {
			k.Priority = v
		}
	}
	if p.PartitionKey != nil && p.PartitionKey.TopLevelSite != "" {
		u, err := url.Parse(p.PartitionKey.TopLevelSite)
		if err != nil || cookies.PartitionKey(u, u, false) == "" {
			return k, invalid("Deserializing cookie partition key failed")
		}
		if !k.Secure {
			return k, invalid("Sanitizing cookie failed")
		}
		k.TopSite, k.CrossSite = cookies.PartitionKey(u, u, false), p.PartitionKey.CrossSite
	}
	k.SourceScheme, k.SourcePort = 1, 80
	if k.Secure {
		k.SourceScheme, k.SourcePort = 2, 443
	}
	if p.SourceScheme != nil {
		n := -1
		for i, name := range sourceSchemes {
			if name == *p.SourceScheme {
				n = i
			}
		}
		switch {
		case n < 0:
			return k, invalid("Invalid cookie source scheme")
		case n == 1 && k.Secure:
			return k, invalid("Secure attribute cannot be set for a cookie with an insecure source scheme")
		}
		k.SourceScheme = n
	}
	if p.SourcePort != nil {
		k.SourcePort = *p.SourcePort
		if k.SourcePort != -1 && (k.SourcePort < 1 || k.SourcePort > 65535) {
			return k, invalid("Invalid source port")
		}
		if from != nil && from.Port() != "" && from.Port() != map[string]string{"http": "80", "https": "443"}[from.Scheme] && from.Port() != strconv.Itoa(k.SourcePort) {
			return k, invalid("Source port does not match the url's specified port")
		}
	}
	return k, nil
}

func (t *cookieTable) keep(j *cookies.CookieJar, p *cookieParam) (bool, error) {
	k, err := p.cookie()
	if err != nil {
		return false, err
	}
	sane, stored := j.Keep(k)
	if !sane {
		return false, invalid("Sanitizing cookie failed")
	}
	return stored, nil
}

func (t *cookieTable) set(c *Call) (any, error) {
	var in cookieParam
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	j, err := t.jar()
	if err != nil {
		return nil, err
	}
	ok, err := t.keep(j, &in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"success": ok}, nil
}

func (t *cookieTable) setAll(c *Call) (any, error) {
	var in struct {
		Cookies []cookieParam `json:"cookies"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	j, err := t.jarOf(c)
	if err != nil {
		return nil, err
	}
	for i := range in.Cookies { // none if one is wrong
		if _, err := in.Cookies[i].cookie(); err != nil {
			return nil, invalid("Invalid cookie fields")
		}
	}
	for i := range in.Cookies {
		if _, err := t.keep(j, &in.Cookies[i]); err != nil {
			return nil, invalid("Invalid cookie fields")
		}
	}
	return nil, nil
}

func (t *cookieTable) delete(c *Call) (any, error) {
	var in struct {
		Name         string        `json:"name"`
		URL          *string       `json:"url"`
		Domain       *string       `json:"domain"`
		Path         string        `json:"path"`
		PartitionKey *partitionKey `json:"partitionKey"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	j, err := t.jar()
	if err != nil {
		return nil, err
	}
	if in.URL == nil && in.Domain == nil {
		return nil, invalid("At least one of the url and domain needs to be specified")
	}
	domain := ""
	if in.Domain != nil {
		domain = *in.Domain
	}
	if domain == "" {
		at := ""
		if in.URL != nil {
			at = *in.URL
		}
		u, err := url.Parse(at)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" {
			return nil, invalid("An http or https url URL must be specified")
		}
		domain = strings.ToLower(u.Hostname())
	}
	var of partitionKey
	if in.PartitionKey != nil {
		of = *in.PartitionKey
	}
	return nil, j.Drop(context.Background(), in.Name, domain, in.Path, of.TopLevelSite, of.CrossSite)
}

func (t *cookieTable) clear(c *Call) (any, error) {
	j, err := t.jarOf(c)
	if err != nil {
		return nil, err
	}
	return nil, j.ClearSince(context.Background(), time.Time{})
}
