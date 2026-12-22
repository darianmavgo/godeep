package cookies

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// CookieJar is a thread-safe RFC 6265 cookie jar implementing http.CookieJar,
// optionally persisted to godeep.db (settings.Store) or a *sql.DB, and bridged
// to JavaScript's document.cookie (excluding HttpOnly cookies from JS).
type CookieJar struct {
	mu      sync.RWMutex
	db      *sql.DB
	store   *settings.Store
	now     func() time.Time
	cookies map[cookieKey]*storedCookie
}

type cookieKey struct {
	domain       string
	path         string
	name         string
	partitionKey string
}

type storedCookie struct {
	Name         string
	Value        string
	Domain       string // normalized lowercase without leading dot
	HostOnly     bool
	Path         string
	Secure       bool
	HttpOnly     bool
	SameSite     http.SameSite
	PartitionKey string // CHIPS top-level site when Partitioned attribute is set
	Expires      time.Time // zero means session cookie
	Persistent   bool
	Created      time.Time
}

// NewCookieJar returns an in-memory RFC 6265 cookie jar.
func NewCookieJar() *CookieJar {
	return &CookieJar{
		now:     time.Now,
		cookies: map[cookieKey]*storedCookie{},
	}
}

// OpenCookieJar opens or creates the cookies table in db and loads all
// non-expired persistent cookies into memory.
func OpenCookieJar(db *sql.DB) (*CookieJar, error) {
	j := NewCookieJar()
	if db == nil {
		return j, nil
	}
	j.db = db
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS cookies (
			domain      TEXT NOT NULL,
			path        TEXT NOT NULL,
			name        TEXT NOT NULL,
			value       TEXT NOT NULL,
			host_only   INTEGER NOT NULL,
			secure      INTEGER NOT NULL,
			http_only   INTEGER NOT NULL,
			same_site   INTEGER NOT NULL,
			expires_ms  INTEGER NOT NULL,
			created_ms  INTEGER NOT NULL,
			PRIMARY KEY (domain, path, name)
		);
	`); err != nil {
		return nil, fmt.Errorf("cookies: migrate: %w", err)
	}
	now := j.now()
	_, _ = db.Exec(`DELETE FROM cookies WHERE expires_ms > 0 AND expires_ms <= ?`, now.UnixMilli())
	rows, err := db.Query(`SELECT domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms FROM cookies`)
	if err != nil {
		return nil, fmt.Errorf("cookies: load: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sc storedCookie
		var hostOnly, secure, httpOnly, sameSite int
		var expMS, createdMS int64
		if err := rows.Scan(&sc.Domain, &sc.Path, &sc.Name, &sc.Value, &hostOnly, &secure, &httpOnly, &sameSite, &expMS, &createdMS); err != nil {
			return nil, err
		}
		sc.HostOnly = hostOnly != 0
		sc.Secure = secure != 0
		sc.HttpOnly = httpOnly != 0
		sc.SameSite = http.SameSite(sameSite)
		if expMS > 0 {
			sc.Expires = time.UnixMilli(expMS)
			sc.Persistent = true
			if !sc.Expires.After(now) {
				continue
			}
		}
		sc.Created = time.UnixMilli(createdMS)
		j.cookies[cookieKey{domain: sc.Domain, path: sc.Path, name: sc.Name, partitionKey: sc.PartitionKey}] = &sc
	}
	return j, rows.Err()
}

// OpenCookieJarStore loads non-expired persistent cookies from godeep.db
// (pkg/settings) and persists subsequent changes to its web_cookies table.
func OpenCookieJarStore(ctx context.Context, st *settings.Store) (*CookieJar, error) {
	j := NewCookieJar()
	if st == nil {
		return j, nil
	}
	if err := j.AttachStore(ctx, st); err != nil {
		return j, err
	}
	return j, nil
}

// HasStore reports whether j is backed by a persistent settings.Store or *sql.DB.
func (j *CookieJar) HasStore() bool {
	if j == nil {
		return false
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.store != nil || j.db != nil
}

// AttachStore attaches a godeep.db settings.Store to j, loading any non-expired
// persisted cookies not already present in memory and persisting existing
// persistent in-memory cookies to st.
func (j *CookieJar) AttachStore(ctx context.Context, st *settings.Store) error {
	if j == nil || st == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.store == st {
		return nil
	}
	j.store = st
	now := j.now()
	_ = st.WebCookiePrune(ctx, now.UnixMilli())
	rows, err := st.WebCookiesLoad(ctx, now.UnixMilli())
	if err != nil {
		return err
	}
	for _, r := range rows {
		sc := &storedCookie{
			Name:     r.Name,
			Value:    r.Value,
			Domain:   r.Domain,
			HostOnly: r.HostOnly,
			Path:     r.Path,
			Secure:   r.Secure,
			HttpOnly: r.HttpOnly,
			SameSite: http.SameSite(r.SameSite),
			Created:  time.UnixMilli(r.CreatedMS),
		}
		if r.ExpiresMS > 0 {
			sc.Expires = time.UnixMilli(r.ExpiresMS)
			sc.Persistent = true
			if !sc.Expires.After(now) {
				continue
			}
		}
		k := cookieKey{domain: sc.Domain, path: sc.Path, name: sc.Name, partitionKey: sc.PartitionKey}
		if _, exists := j.cookies[k]; !exists {
			j.cookies[k] = sc
		}
	}
	for _, sc := range j.cookies {
		if sc.Persistent && sc.Expires.After(now) {
			j.upsertDBLocked(sc)
		}
	}
	return nil
}

// Count returns the number of currently stored non-expired cookies.
func (j *CookieJar) Count() int {
	if j == nil {
		return 0
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	now := j.now()
	n := 0
	for _, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			continue
		}
		n++
	}
	return n
}

// SetCookies stores cookies received from an HTTP response for u.
func (j *CookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if j == nil || u == nil || len(cookies) == 0 {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range cookies {
		j.storeOneLocked(u, c, false)
	}
}

// Cookies returns the cookies to send in an HTTP request to u.
func (j *CookieJar) Cookies(u *url.URL) []*http.Cookie {
	return j.CookiesForRequest(u, true, true)
}

// CookiesForRequest returns cookies to send for u, enforcing SameSite rules
// for a safe HTTP method (GET/HEAD).
func (j *CookieJar) CookiesForRequest(u *url.URL, sameSite bool, isTopLevelNav bool) []*http.Cookie {
	return j.CookiesForRequestMethod(u, sameSite, isTopLevelNav, http.MethodGet)
}

// CookiesForRequestMethod returns cookies to send for u, enforcing RFC 6265bis
// SameSite rules taking the HTTP method into account (SameSite=Lax only permits
// safe top-level navigations).
func (j *CookieJar) CookiesForRequestMethod(u *url.URL, sameSite bool, isTopLevelNav bool, method string) []*http.Cookie {
	return j.CookiesForRequestWithSite(u, "", sameSite, isTopLevelNav, method)
}

// CookiesForRequestWithSite returns cookies to send for u under topLevelSite,
// enforcing both RFC 6265bis SameSite and CHIPS Partitioned cookie isolation.
func (j *CookieJar) CookiesForRequestWithSite(u *url.URL, topLevelSite string, sameSite bool, isTopLevelNav bool, method string) []*http.Cookie {
	if j == nil || u == nil {
		return nil
	}
	partKey := strings.ToLower(strings.TrimSpace(topLevelSite))
	j.mu.RLock()
	defer j.mu.RUnlock()
	matched := j.matchingLocked(u, true)
	safeNav := isTopLevelNav && isSafeMethod(method)
	var out []*http.Cookie
	for _, c := range matched {
		if c.PartitionKey != "" && c.PartitionKey != partKey {
			continue
		}
		if !sameSite {
			switch c.SameSite {
			case http.SameSiteStrictMode:
				continue
			case http.SameSiteLaxMode, http.SameSiteDefaultMode:
				if !safeNav {
					continue
				}
			case http.SameSiteNoneMode:
				if !c.Secure || !strings.EqualFold(u.Scheme, "https") {
					continue
				}
			}
		}
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}

// SetCookiesForSite stores Set-Cookie values for u scoped to topLevelSite for
// any cookie carrying the CHIPS Partitioned attribute.
func (j *CookieJar) SetCookiesForSite(u *url.URL, topLevelSite string, cookies []*http.Cookie) {
	if j == nil || u == nil || len(cookies) == 0 {
		return
	}
	partKey := strings.ToLower(strings.TrimSpace(topLevelSite))
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range cookies {
		j.storeOneLockedPartitioned(u, c, false, partKey)
	}
}

func isSafeMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}

// DocumentCookie returns the "name=value; name2=value2" string visible to
// JavaScript's document.cookie (omitting HttpOnly cookies).
func (j *CookieJar) DocumentCookie(u *url.URL) string {
	if j == nil || u == nil {
		return ""
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	matched := j.matchingLocked(u, false)
	if len(matched) == 0 {
		return ""
	}
	parts := make([]string, len(matched))
	for i, c := range matched {
		parts[i] = c.Name + "=" + c.Value
	}
	return strings.Join(parts, "; ")
}

// SetDocumentCookie parses and stores a cookie assigned via document.cookie.
// Per RFC 6265 / HTML, HttpOnly cookies cannot be created or overwritten by JS.
func (j *CookieJar) SetDocumentCookie(u *url.URL, raw string) {
	if j == nil || u == nil {
		return
	}
	c := parseSetCookieString(raw)
	if c == nil || c.Name == "" {
		return
	}
	c.HttpOnly = false
	j.mu.Lock()
	defer j.mu.Unlock()
	j.storeOneLocked(u, c, true)
}

func (j *CookieJar) storeOneLocked(u *url.URL, c *http.Cookie, fromJS bool) {
	j.storeOneLockedPartitioned(u, c, fromJS, "")
}

func (j *CookieJar) storeOneLockedPartitioned(u *url.URL, c *http.Cookie, fromJS bool, topLevelSite string) {
	if c == nil || c.Name == "" {
		return
	}
	host := canonicalHost(u.Hostname())
	if host == "" {
		return
	}
	now := j.now()

	// Domain validation (RFC 6265 §5.3).
	domain := host
	hostOnly := true
	if rawDom := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "."); rawDom != "" {
		if !domainMatches(host, rawDom) {
			return
		}
		// Reject setting cookies on bare TLDs (no dot) unless matching host exactly (e.g. localhost).
		if !strings.Contains(rawDom, ".") && rawDom != host {
			return
		}
		domain = rawDom
		hostOnly = false
	}

	// Path defaulting.
	path := strings.TrimSpace(c.Path)
	if path == "" || !strings.HasPrefix(path, "/") {
		path = defaultCookiePath(u.Path)
	}

	// Prefix rules (__Secure- and __Host-), SameSite=None; Secure (RFC 6265bis §5.3.7),
	// and CHIPS Partitioned; Secure.
	isSecureScheme := strings.EqualFold(u.Scheme, "https")
	if c.SameSite == http.SameSiteNoneMode && !c.Secure {
		return
	}
	if c.Partitioned && (!c.Secure || !isSecureScheme) {
		return
	}
	if strings.HasPrefix(c.Name, "__Secure-") && (!c.Secure || !isSecureScheme) {
		return
	}
	if strings.HasPrefix(c.Name, "__Host-") && (!c.Secure || !isSecureScheme || !hostOnly || path != "/") {
		return
	}

	partKey := ""
	if c.Partitioned {
		partKey = topLevelSite
		if partKey == "" {
			partKey = canonicalHost(u.Hostname())
		}
	}
	key := cookieKey{domain: domain, path: path, name: c.Name, partitionKey: partKey}
	if fromJS {
		if existing, ok := j.cookies[key]; ok && existing.HttpOnly {
			return // JS cannot overwrite HttpOnly cookies
		}
	}

	// Expiry calculation (Max-Age takes precedence over Expires).
	var expires time.Time
	persistent := false
	expired := false
	switch {
	case c.MaxAge < 0:
		expired = true
	case c.MaxAge > 0:
		expires = now.Add(time.Duration(c.MaxAge) * time.Second)
		persistent = true
	case !c.Expires.IsZero():
		expires = c.Expires
		persistent = true
		if !expires.After(now) {
			expired = true
		}
	}

	if expired {
		delete(j.cookies, key)
		j.deleteDBLocked(key)
		return
	}

	created := now
	if prev, ok := j.cookies[key]; ok {
		created = prev.Created
	}
	sc := &storedCookie{
		Name:         c.Name,
		Value:        c.Value,
		Domain:       domain,
		HostOnly:     hostOnly,
		Path:         path,
		Secure:       c.Secure,
		HttpOnly:     c.HttpOnly,
		SameSite:     c.SameSite,
		PartitionKey: partKey,
		Expires:      expires,
		Persistent:   persistent,
		Created:      created,
	}
	j.cookies[key] = sc
	if sc.Persistent {
		j.upsertDBLocked(sc)
	} else {
		// Session cookie replaces any previous persistent cookie on disk.
		j.deleteDBLocked(key)
	}
}

func (j *CookieJar) matchingLocked(u *url.URL, includeHTTPOnly bool) []*storedCookie {
	host := canonicalHost(u.Hostname())
	if host == "" {
		return nil
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	isHTTPS := strings.EqualFold(u.Scheme, "https")
	now := j.now()

	var matched []*storedCookie
	for _, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			continue
		}
		if c.HttpOnly && !includeHTTPOnly {
			continue
		}
		if c.Secure && !isHTTPS {
			continue
		}
		if c.HostOnly {
			if host != c.Domain {
				continue
			}
		} else if !domainMatches(host, c.Domain) {
			continue
		}
		if !pathMatches(path, c.Path) {
			continue
		}
		matched = append(matched, c)
	}
	// RFC 6265 §5.4: longer paths first, then earlier creation time.
	sort.Slice(matched, func(i, k int) bool {
		if len(matched[i].Path) != len(matched[k].Path) {
			return len(matched[i].Path) > len(matched[k].Path)
		}
		if !matched[i].Created.Equal(matched[k].Created) {
			return matched[i].Created.Before(matched[k].Created)
		}
		return matched[i].Name < matched[k].Name
	})
	return matched
}

func (j *CookieJar) upsertDBLocked(c *storedCookie) {
	if j.store != nil {
		var expMS int64
		if c.Persistent {
			expMS = c.Expires.UnixMilli()
		}
		_ = j.store.WebCookiePut(context.Background(), settings.WebCookie{
			Domain:    c.Domain,
			Path:      c.Path,
			Name:      c.Name,
			Value:     c.Value,
			HostOnly:  c.HostOnly,
			Secure:    c.Secure,
			HttpOnly:  c.HttpOnly,
			SameSite:  int(c.SameSite),
			ExpiresMS: expMS,
			CreatedMS: c.Created.UnixMilli(),
		})
	}
	if j.db == nil {
		return
	}
	_, _ = j.db.Exec(`
		INSERT INTO cookies(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(domain, path, name) DO UPDATE SET
			value = excluded.value,
			host_only = excluded.host_only,
			secure = excluded.secure,
			http_only = excluded.http_only,
			same_site = excluded.same_site,
			expires_ms = excluded.expires_ms,
			created_ms = excluded.created_ms
	`, c.Domain, c.Path, c.Name, c.Value, boolInt(c.HostOnly), boolInt(c.Secure), boolInt(c.HttpOnly),
		int(c.SameSite), c.Expires.UnixMilli(), c.Created.UnixMilli())
}

func (j *CookieJar) deleteDBLocked(k cookieKey) {
	if j.store != nil {
		_ = j.store.WebCookieDelete(context.Background(), k.domain, k.path, k.name)
	}
	if j.db == nil {
		return
	}
	_, _ = j.db.Exec(`DELETE FROM cookies WHERE domain = ? AND path = ? AND name = ?`, k.domain, k.path, k.name)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func canonicalHost(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

func domainMatches(host, domain string) bool {
	if host == domain {
		return true
	}
	if net.ParseIP(host) != nil {
		return false
	}
	return strings.HasSuffix(host, "."+domain)
}

func pathMatches(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		if strings.HasSuffix(cookiePath, "/") || (len(reqPath) > len(cookiePath) && reqPath[len(cookiePath)] == '/') {
			return true
		}
	}
	return false
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || !strings.HasPrefix(reqPath, "/") {
		return "/"
	}
	i := strings.LastIndexByte(reqPath, '/')
	if i <= 0 {
		return "/"
	}
	return reqPath[:i]
}

func parseSetCookieString(raw string) *http.Cookie {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return nil
	}
	name, val, ok := strings.Cut(strings.TrimSpace(parts[0]), "=")
	if !ok {
		return nil
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	c := &http.Cookie{Name: name, Value: strings.TrimSpace(val)}
	for _, attr := range parts[1:] {
		attr = strings.TrimSpace(attr)
		if attr == "" {
			continue
		}
		ak, av, hasVal := strings.Cut(attr, "=")
		ak = strings.ToLower(strings.TrimSpace(ak))
		av = strings.TrimSpace(av)
		switch ak {
		case "domain":
			if hasVal {
				c.Domain = av
			}
		case "path":
			if hasVal {
				c.Path = av
			}
		case "max-age":
			if hasVal {
				if sec, err := strconv.Atoi(av); err == nil {
					if sec <= 0 {
						c.MaxAge = -1
					} else {
						c.MaxAge = sec
					}
				}
			}
		case "expires":
			if hasVal {
				for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC, "Mon, 02-Jan-2006 15:04:05 MST"} {
					if t, err := time.Parse(layout, av); err == nil {
						c.Expires = t
						break
					}
				}
			}
		case "secure":
			c.Secure = true
		case "httponly":
			c.HttpOnly = true
		case "partitioned":
			c.Partitioned = true
		case "samesite":
			switch strings.ToLower(av) {
			case "lax":
				c.SameSite = http.SameSiteLaxMode
			case "strict":
				c.SameSite = http.SameSiteStrictMode
			case "none":
				c.SameSite = http.SameSiteNoneMode
			}
		}
	}
	return c
}
