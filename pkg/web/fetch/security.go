package fetch

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Subresource Integrity (W3C SRI: sha256, sha384, sha512)
// ---------------------------------------------------------------------------

// plainBase64 is s in the usual letters and without padding, as a checksum may be
// written in others and without; or "" if s is no base64.
func plainBase64(s string) string {
	s = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(s, "="))
	if strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '+' && r != '/'
	}) {
		return ""
	}
	return s
}

// HasSRI reports whether integrity asks for a hash that VerifySRI knows.
func HasSRI(integrity string) bool {
	return VerifySRI(integrity, []byte("a")) != nil || VerifySRI(integrity, []byte("b")) != nil
}

// VerifySRI verifies body against an HTML integrity attribute (e.g.
// "sha256-... sha384-..."). Returns nil if integrity is empty or contains no
// recognized algorithms, or if at least one hash of the strongest recognized
// algorithm matches body.
func VerifySRI(integrity string, body []byte) error {
	integrity = strings.TrimSpace(integrity)
	if integrity == "" {
		return nil
	}
	type tok struct {
		alg    string
		weight int
		digest string
	}
	var toks []tok
	maxWeight := 0
	for _, field := range strings.Fields(integrity) {
		if n, long := strings.CutPrefix(field, "sha-"); long {
			field = "sha" + n
		}
		alg, rest, ok := strings.Cut(field, "-")
		if !ok {
			continue
		}
		// Strip optional ?options suffix per SRI spec.
		if q := strings.IndexByte(rest, '?'); q >= 0 {
			rest = rest[:q]
		}
		rest = plainBase64(rest)
		if rest == "" {
			continue
		}
		var w int
		switch alg {
		case "sha256":
			w = 256
		case "sha384":
			w = 384
		case "sha512":
			w = 512
		default:
			continue
		}
		if w > maxWeight {
			maxWeight = w
		}
		toks = append(toks, tok{alg: alg, weight: w, digest: rest})
	}
	if len(toks) == 0 {
		return nil
	}
	var sum256, sum384, sum512 string
	for _, t := range toks {
		if t.weight != maxWeight {
			continue
		}
		var got string
		switch t.alg {
		case "sha256":
			if sum256 == "" {
				h := sha256.Sum256(body)
				sum256 = base64.StdEncoding.EncodeToString(h[:])
			}
			got = sum256
		case "sha384":
			if sum384 == "" {
				h := sha512.Sum384(body)
				sum384 = base64.StdEncoding.EncodeToString(h[:])
			}
			got = sum384
		case "sha512":
			if sum512 == "" {
				h := sha512.Sum512(body)
				sum512 = base64.StdEncoding.EncodeToString(h[:])
			}
			got = sum512
		}
		if plainBase64(got) == t.digest {
			return nil
		}
	}
	return fmt.Errorf("SRI integrity check failed (%s mismatch)", toks[0].alg)
}

// ---------------------------------------------------------------------------
// HSTS (RFC 6797 Strict-Transport-Security)
// ---------------------------------------------------------------------------

type hstsEntry struct {
	expires           time.Time
	includeSubDomains bool
}

// HSTSStore remembers Strict-Transport-Security policies per host and upgrades
// matching http:// requests to https://.
type HSTSStore struct {
	mu      sync.RWMutex
	entries map[string]hstsEntry
}

// NewHSTSStore creates an empty HSTSStore.
func NewHSTSStore() *HSTSStore {
	return &HSTSStore{entries: make(map[string]hstsEntry)}
}

// Observe records a Strict-Transport-Security header received over HTTPS.
func (s *HSTSStore) Observe(u *url.URL, header string, now time.Time) {
	if s == nil || u == nil || !strings.EqualFold(u.Scheme, "https") {
		return
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || isLoopbackHost(host) {
		return
	}
	var maxAge int64 = -1
	includeSub := false
	for _, part := range strings.Split(header, ";") {
		p := strings.TrimSpace(part)
		low := strings.ToLower(p)
		if low == "includesubdomains" {
			includeSub = true
		} else if strings.HasPrefix(low, "max-age=") {
			v := strings.Trim(strings.TrimSpace(p[len("max-age="):]), `"`)
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
				maxAge = n
			}
		}
	}
	if maxAge < 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxAge == 0 {
		delete(s.entries, host)
		return
	}
	s.entries[host] = hstsEntry{
		expires:           now.Add(time.Duration(maxAge) * time.Second),
		includeSubDomains: includeSub,
	}
}

// Upgrade upgrades u from http:// to https:// if its host (or a parent domain
// with includeSubDomains) has a live HSTS policy.
func (s *HSTSStore) Upgrade(u *url.URL, now time.Time) (*url.URL, bool) {
	if s == nil || u == nil || !strings.EqualFold(u.Scheme, "http") {
		return u, false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || isLoopbackHost(host) {
		return u, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e, ok := s.entries[host]; ok && now.Before(e.expires) {
		cp := *u
		cp.Scheme = "https"
		if cp.Port() == "80" {
			cp.Host = host
		}
		return &cp, true
	}
	// Check parent domains for includeSubDomains.
	cur := host
	for {
		dot := strings.IndexByte(cur, '.')
		if dot < 0 {
			break
		}
		cur = cur[dot+1:]
		if e, ok := s.entries[cur]; ok && e.includeSubDomains && now.Before(e.expires) {
			cp := *u
			cp.Scheme = "https"
			if cp.Port() == "80" {
				cp.Host = host
			}
			return &cp, true
		}
	}
	return u, false
}

// ---------------------------------------------------------------------------
// CORS Preflight & Response Enforcement (WHATWG Fetch)
// ---------------------------------------------------------------------------

// NeedsCORSPreflight reports whether a cross-origin CORS request requires an
// OPTIONS preflight per WHATWG Fetch §4.5.
func NeedsCORSPreflight(method string, hdr http.Header) bool {
	return !simpleMethod(strings.ToUpper(strings.TrimSpace(method))) || len(unsafeHeaders(hdr)) > 0
}

// CheckCORSResponse validates a cross-origin response's Access-Control-Allow-*
// headers against initiatorOrigin and withCredentials.
func CheckCORSResponse(initiatorOrigin string, withCredentials bool, respHeader http.Header) error {
	if initiatorOrigin == "" {
		return nil
	}
	acao := strings.Join(respHeader.Values("Access-Control-Allow-Origin"), ", ")
	if acao == "" {
		return corsf("No 'Access-Control-Allow-Origin' header is present on the requested resource.")
	}
	if acao == "*" {
		if withCredentials {
			e := corsf("The value of the 'Access-Control-Allow-Origin' header in the response must not be the wildcard '*' when the request's credentials mode is 'include'.")
			e.creds = true
			return e
		}
		return nil
	}
	if acao != initiatorOrigin {
		e := corsf("The 'Access-Control-Allow-Origin' header has a value '%s' that is not equal to the supplied origin.", asShown(acao))
		if u, err := url.Parse(acao); strings.ContainsAny(acao, ", ") {
			e = corsf("The 'Access-Control-Allow-Origin' header contains multiple values '%s', but only one is allowed.", asShown(acao))
		} else if acao != "null" && (err != nil || u.Scheme == "" || u.Host == "") {
			e = corsf("The 'Access-Control-Allow-Origin' header contains the invalid value '%s'.", asShown(acao))
		}
		e.header = true
		return e
	}
	if v := strings.Join(respHeader.Values("Access-Control-Allow-Credentials"), ", "); withCredentials && v != "true" {
		e := corsf("The value of the 'Access-Control-Allow-Credentials' header in the response is '%s' which must be 'true' when the request's credentials mode is 'include'.", asShown(v))
		e.creds = true
		return e
	}
	return nil
}

// ---------------------------------------------------------------------------
// Mixed Content (W3C Mixed Content Level 2)
// ---------------------------------------------------------------------------

type upgradesKey struct{}

// WithUpgrades has the requests made with ctx, and where they are redirected to,
// go over https: the page that makes them asks for upgrade-insecure-requests.
func WithUpgrades(ctx context.Context) context.Context {
	return context.WithValue(ctx, upgradesKey{}, true)
}

// Upgrades reports whether ctx is of WithUpgrades.
func Upgrades(ctx context.Context) bool { return ctx.Value(upgradesKey{}) == true }

type noMixedKey struct{}

// WithoutMixed refuses the requests made with ctx a redirect to http.
func WithoutMixed(ctx context.Context) context.Context {
	return context.WithValue(ctx, noMixedKey{}, true)
}

// CheckMixedContent blocks active http:// subresources (script, style, iframe,
// fetch) loaded by an https:// page (loopback hosts are potentially trustworthy
// and always permitted).
func CheckMixedContent(pageURL, targetURL *url.URL, dest string) error {
	// What is asked of the local network is held to that (addressspace.go).
	if !Mixed(pageURL, targetURL) || hostSpace(targetURL.Hostname()) != "" {
		return nil
	}
	switch strings.ToLower(dest) {
	case "script", "style", "iframe", "empty", "fetch", "xmlhttprequest", "worker", "sharedworker", "serviceworker", "eventsource", "font", "track", "websocket":
		return &MixedError{fmt.Sprintf("mixed content blocked: active %s %s from %s", dest, targetURL.String(), pageURL.Scheme)}
	default:
		return nil
	}
}

// MixedError is that an https page may not ask for something over http.
type MixedError struct{ says string }

func (e *MixedError) Error() string { return e.says }

// Mixed reports whether page is over https and target over http, and not of this computer.
func Mixed(page, target *url.URL) bool {
	return page != nil && target != nil && strings.EqualFold(page.Scheme, "https") &&
		(strings.EqualFold(target.Scheme, "http") || strings.EqualFold(target.Scheme, "ws")) && !isLoopbackHost(target.Hostname())
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.IsLoopback()
	}
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// OnlyHTTPS reports whether host has said that it is only for https.
func (f *Fetcher) OnlyHTTPS(host string) bool {
	_, up := f.hsts().Upgrade(&url.URL{Scheme: "http", Host: host}, time.Now())
	return up
}
