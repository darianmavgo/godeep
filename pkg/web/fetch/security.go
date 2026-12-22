package fetch

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Subresource Integrity (W3C SRI: sha256, sha384, sha512)
// ---------------------------------------------------------------------------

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
		alg, rest, ok := strings.Cut(field, "-")
		if !ok {
			continue
		}
		// Strip optional ?options suffix per SRI spec.
		if q := strings.IndexByte(rest, '?'); q >= 0 {
			rest = rest[:q]
		}
		var w int
		switch strings.ToLower(alg) {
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
		toks = append(toks, tok{alg: strings.ToLower(alg), weight: w, digest: rest})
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
		if got == t.digest {
			return nil
		}
	}
	return fmt.Errorf("SRI integrity check failed (%s mismatch)", toks[0].alg)
}

// ---------------------------------------------------------------------------
// Content Security Policy (W3C CSP3)
// ---------------------------------------------------------------------------

// CSPPolicy is a parsed Content-Security-Policy header.
type CSPPolicy struct {
	Directives              map[string][]string
	UpgradeInsecureRequests bool
}

// ParseCSP parses a Content-Security-Policy header value.
func ParseCSP(header string) *CSPPolicy {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	p := &CSPPolicy{Directives: make(map[string][]string)}
	for _, rawDir := range strings.Split(header, ";") {
		fields := strings.Fields(strings.TrimSpace(rawDir))
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(fields[0])
		if name == "upgrade-insecure-requests" {
			p.UpgradeInsecureRequests = true
			continue
		}
		// Per CSP3, duplicate directive names are ignored (first wins).
		if _, exists := p.Directives[name]; exists {
			continue
		}
		p.Directives[name] = fields[1:]
	}
	if len(p.Directives) == 0 && !p.UpgradeInsecureRequests {
		return nil
	}
	return p
}

// Allows reports whether targetURL is permitted by directive (falling back to
// default-src) for a document at pageOrigin.
func (p *CSPPolicy) Allows(directive, pageOrigin, targetURL, nonce string) bool {
	if p == nil {
		return true
	}
	sources, ok := p.Directives[strings.ToLower(directive)]
	if !ok {
		sources, ok = p.Directives["default-src"]
		if !ok {
			return true
		}
	}
	if len(sources) == 0 {
		return false
	}
	tu, err := url.Parse(targetURL)
	if err != nil {
		return false
	}
	pu, _ := url.Parse(pageOrigin)

	for _, rawSrc := range sources {
		src := strings.TrimSpace(rawSrc)
		low := strings.ToLower(src)
		switch {
		case low == "'none'":
			return false
		case low == "*":
			if tu.Scheme == "http" || tu.Scheme == "https" || tu.Scheme == "ws" || tu.Scheme == "wss" {
				return true
			}
		case low == "'self'":
			if pu != nil && SameOrigin(pu, tu) {
				return true
			}
		case strings.HasPrefix(low, "'nonce-") && strings.HasSuffix(low, "'"):
			if nonce != "" && src[7:len(src)-1] == nonce {
				return true
			}
		case strings.HasSuffix(low, ":") && !strings.Contains(low, "/"):
			// Scheme source: https:, data:, blob:
			if strings.EqualFold(tu.Scheme+":", low) {
				return true
			}
		default:
			if cspHostMatch(low, tu) {
				return true
			}
		}
	}
	return false
}

func cspHostMatch(expr string, target *url.URL) bool {
	if target == nil {
		return false
	}
	// Strip optional scheme from expr.
	if scheme, rest, ok := strings.Cut(expr, "://"); ok {
		if !strings.EqualFold(target.Scheme, scheme) {
			return false
		}
		expr = rest
	}
	// Split host and optional path prefix.
	hostPat := expr
	pathPat := ""
	if idx := strings.IndexByte(expr, '/'); idx >= 0 {
		hostPat = expr[:idx]
		pathPat = expr[idx:]
	}
	// Strip optional port from hostPat for simple matching.
	if h, port, ok := strings.Cut(hostPat, ":"); ok {
		if port != "*" && target.Port() != "" && target.Port() != port {
			return false
		}
		hostPat = h
	}
	th := strings.ToLower(target.Hostname())
	if strings.HasPrefix(hostPat, "*.") {
		suffix := hostPat[1:] // ".example.com"
		if !strings.HasSuffix(th, suffix) && th != hostPat[2:] {
			return false
		}
	} else if th != hostPat {
		return false
	}
	if pathPat != "" {
		if strings.HasSuffix(pathPat, "/") {
			return strings.HasPrefix(target.Path, pathPat)
		}
		return target.Path == pathPat
	}
	return true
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
	m := strings.ToUpper(strings.TrimSpace(method))
	if m != http.MethodGet && m != http.MethodHead && m != http.MethodPost {
		return true
	}
	for k, vals := range hdr {
		low := strings.ToLower(k)
		switch low {
		case "accept", "accept-language", "content-language", "range", "referer", "origin", "user-agent":
			continue
		case "content-type":
			ct := strings.ToLower(strings.TrimSpace(strings.Split(strings.Join(vals, ","), ";")[0]))
			if ct != "application/x-www-form-urlencoded" && ct != "multipart/form-data" && ct != "text/plain" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// CheckCORSResponse validates a cross-origin response's Access-Control-Allow-*
// headers against initiatorOrigin and withCredentials.
func CheckCORSResponse(initiatorOrigin string, withCredentials bool, respHeader http.Header) error {
	if initiatorOrigin == "" {
		return nil
	}
	acao := strings.TrimSpace(respHeader.Get("Access-Control-Allow-Origin"))
	if acao == "" {
		return fmt.Errorf("CORS blocked: missing Access-Control-Allow-Origin for %s", initiatorOrigin)
	}
	if withCredentials {
		if acao == "*" {
			return fmt.Errorf("CORS blocked: wildcard Access-Control-Allow-Origin not allowed with credentials")
		}
		if !strings.EqualFold(acao, initiatorOrigin) {
			return fmt.Errorf("CORS blocked: Access-Control-Allow-Origin %q does not match %q", acao, initiatorOrigin)
		}
		if !strings.EqualFold(strings.TrimSpace(respHeader.Get("Access-Control-Allow-Credentials")), "true") {
			return fmt.Errorf("CORS blocked: missing Access-Control-Allow-Credentials: true")
		}
		return nil
	}
	if acao != "*" && !strings.EqualFold(acao, initiatorOrigin) {
		return fmt.Errorf("CORS blocked: Access-Control-Allow-Origin %q does not match %q", acao, initiatorOrigin)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Mixed Content (W3C Mixed Content Level 2)
// ---------------------------------------------------------------------------

// CheckMixedContent blocks active http:// subresources (script, style, iframe,
// fetch) loaded by an https:// page (loopback hosts are potentially trustworthy
// and always permitted).
func CheckMixedContent(pageURL, targetURL *url.URL, dest string) error {
	if pageURL == nil || targetURL == nil {
		return nil
	}
	if !strings.EqualFold(pageURL.Scheme, "https") || !strings.EqualFold(targetURL.Scheme, "http") {
		return nil
	}
	if isLoopbackHost(targetURL.Hostname()) {
		return nil
	}
	switch strings.ToLower(dest) {
	case "script", "style", "iframe", "empty", "fetch":
		return fmt.Errorf("mixed content blocked: active %s %s from %s", dest, targetURL.String(), pageURL.Scheme)
	default:
		return nil
	}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")
}
