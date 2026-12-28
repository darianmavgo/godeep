package cookies

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// crossSite marks the partition of a request with another site between it
// and the page in the address bar.
const crossSite = " cross-site"

// PartitionKey names the partition (CHIPS) that Partitioned cookies are kept
// in for a request to u: the site of the page in the address bar, top, and
// whether another site comes between, as in Chromium. crossSiteFrame says
// that the request is made in a frame that is, or is inside, a page of
// another site than top's. For a page loaded into the tab itself top is u.
// The key is "" when top is no web page: there is no partition then.
func PartitionKey(top, u *url.URL, crossSiteFrame bool) string {
	key := site(top)
	if key == "" {
		return ""
	}
	if crossSiteFrame || key != site(u) {
		key += crossSite
	}
	return key
}

// fromOtherSite says of a PartitionKey that what it is for is in a page of
// another site. Only cookies with SameSite=None are there, and can be set.
func fromOtherSite(partition string) bool { return strings.HasSuffix(partition, crossSite) }

// limited is before a PartitionKey whose pages get no cookies of other sites, whatever the
// settings say.
const limited = "!"

// Limited is partition with no cookies of other sites but Partitioned ones, as the
// developer tools can want it for a page (CookieSettingOverride::kForceDisableThirdPartyCookies).
func Limited(partition string) string {
	if !fromOtherSite(partition) || strings.HasPrefix(partition, limited) {
		return partition
	}
	return limited + partition
}

func unlimited(partition string) string { return strings.TrimPrefix(partition, limited) }

// thirdParty is whether pages may use the cookies of other sites (CookieControlsMode):
// 0 yes, 1 no, 2 not in incognito windows.
const (
	thirdParty  = "preference.profile.cookie_controls_mode"
	siteCookies = "site_permission.cookies"
)

// Incognito says that j is that of incognito windows.
func (j *CookieJar) Incognito() {
	j.mu.Lock()
	j.private = true
	j.mu.Unlock()
}

// BlocksThirdParty reports whether pages get no cookies of other sites but
// Partitioned ones, and can set no others.
func (j *CookieJar) BlocksThirdParty() bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.refusesLocked(crossSite)
}

func (j *CookieJar) blocksAllLocked() bool {
	return j.mode != nil && j.mode.Get(siteCookies) == "block"
}

func (j *CookieJar) refusesLocked(partition string) bool {
	if !fromOtherSite(partition) {
		return false
	}
	if strings.HasPrefix(partition, limited) {
		return true
	}
	how := j.mode.Int(thirdParty)
	return how == 1 || how == 2 && j.private
}

// StorageKey is by what scripts of origin keep things in a partition: by origin
// alone, unless another site comes between.
func StorageKey(origin, partition string) string {
	if origin == "" || partition != "" && !fromOtherSite(partition) {
		return origin
	}
	if partition == "" { // below what is no web page, such as a file
		return origin + "^null"
	}
	return origin + "^" + strings.TrimSuffix(unlimited(partition), crossSite)
}

func site(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	domain := RegistrableDomain(u.Hostname())
	if scheme != "http" && scheme != "https" || domain == "" {
		return ""
	}
	return scheme + "://" + domain
}

// RegistrableDomain is the part of host that one owner registers, by the
// Public Suffix List: "example.co.uk" for "www.example.co.uk". An address, a
// single label or a public suffix is its own.
func RegistrableDomain(host string) string {
	h := canonicalHost(host)
	if net.ParseIP(h) != nil {
		return h
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil {
		return d
	}
	return h
}

// Registrable reports whether RegistrableDomain is that of an owner, not host itself for
// want of one.
func Registrable(host string) bool {
	h := canonicalHost(host)
	_, err := publicsuffix.EffectiveTLDPlusOne(h)
	return err == nil && net.ParseIP(h) == nil
}

// publicSuffix reports whether anyone may have a name under host, so that
// what is below it are different sites.
func publicSuffix(host string) bool {
	if net.ParseIP(host) != nil {
		return false
	}
	suffix, listed := publicsuffix.PublicSuffix(host)
	return suffix == host && (listed || !strings.Contains(host, "."))
}
