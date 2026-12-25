package fetch

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
)

// hostNames writes the hosts of URLs in ASCII with the options that Chromium
// gives ICU for them in url/url_idna_icu.cc: hyphens, empty labels and long
// ones are let through.
var hostNames = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.StrictDomainName(false), idna.CheckHyphens(false))

// HostName is host in ASCII and small letters, as addresses have it.
func HostName(host string) (string, error) { return hostNames.ToASCII(host) }

// usualPort are the ports that addresses leave out.
var usualPort = map[string]string{"http": "80", "ws": "80", "https": "443", "wss": "443", "ftp": "21"}

// Resolve is ref, seen from base, as Chromium writes it.
func Resolve(base, ref *url.URL) *url.URL { return Canonical(base.ResolveReference(ref)) }

// Canonical is u with its host as Chromium writes it (url/url_canon_host.cc):
// in small letters and ASCII, without the port that its scheme has anyway, and
// with a path. It doesn't change u.
func Canonical(u *url.URL) *url.URL {
	usual, ok := usualPort[u.Scheme]
	if !ok || u.Host == "" {
		return u
	}
	host := strings.ToLower(u.Host)
	if strings.ContainsFunc(host, func(r rune) bool { return r > 0x7e }) {
		if name, err := HostName(u.Hostname()); err == nil && name != "" {
			if host = name; u.Port() != "" {
				host = net.JoinHostPort(name, u.Port())
			}
		}
	}
	host = strings.TrimSuffix(strings.TrimSuffix(host, ":"+usual), ":")
	if host == u.Host && u.Path != "" {
		return u
	}
	c := *u
	c.Host = host
	if c.Path == "" {
		c.Path = "/"
	}
	return &c
}
