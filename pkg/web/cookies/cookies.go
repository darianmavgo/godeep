package cookies

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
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
	newest  time.Time // the Created of the newest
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
	PartitionKey string    // of a Partitioned cookie (PartitionKey), else ""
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

			PartitionKey: r.PartitionKey,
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

// SetCookies stores cookies received from an HTTP response for u, loaded into
// the tab itself.
func (j *CookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.SetCookiesInPartition(u, PartitionKey(u, u, false), cookies)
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
	return j.CookiesInPartition(u, PartitionKey(u, u, false), sameSite, isTopLevelNav, method)
}

// CookiesInPartition returns cookies to send for u: under the SameSite rules,
// and of the Partitioned ones those of partition (a PartitionKey).
func (j *CookieJar) CookiesInPartition(u *url.URL, partition string, sameSite bool, isTopLevelNav bool, method string) []*http.Cookie {
	if j == nil || u == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	matched := j.matchingLocked(u, partition, true)
	safeNav := isTopLevelNav && isSafeMethod(method)
	var out []*http.Cookie
	for _, c := range matched {
		if !sameSite {
			switch c.SameSite {
			case http.SameSiteStrictMode:
				continue
			case http.SameSiteNoneMode:
				if !c.Secure || !secure(u) {
					continue
				}
			case http.SameSiteLaxMode:
				if !safeNav {
					continue
				}
			default: // not said: Lax, but a sign-in may come back to a new one by POST
				if !safeNav && !(isTopLevelNav && j.now().Sub(c.Created) < laxPost) {
					continue
				}
			}
		}
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}

// SetCookiesInPartition stores cookies received from an HTTP response for u,
// the Partitioned ones in partition (a PartitionKey).
func (j *CookieJar) SetCookiesInPartition(u *url.URL, partition string, cookies []*http.Cookie) {
	if j == nil || u == nil || len(cookies) == 0 {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range cookies {
		j.storeOneLocked(u, c, false, partition)
	}
}

func isSafeMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	return false
}

// laxPost is how long a cookie that doesn't say its SameSite goes with a POST
// from another site too, as in Chromium.
const laxPost = 2 * time.Minute

// secure reports whether Secure cookies go to u: over TLS, and to this computer.
func secure(u *url.URL) bool {
	h := canonicalHost(u.Hostname())
	return strings.EqualFold(u.Scheme, "https") || h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "127.0.0.1" || h == "::1"
}

// DocumentCookie returns the "name=value; name2=value2" string visible to
// JavaScript's document.cookie (omitting HttpOnly cookies) in a page at u,
// with the Partitioned cookies of partition (a PartitionKey).
// In a frame of another site (not sameSite) it has only those with SameSite=None.
func (j *CookieJar) DocumentCookie(u *url.URL, partition string, sameSite bool) string {
	if j == nil || u == nil {
		return ""
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	matched := j.matchingLocked(u, partition, false)
	if !sameSite {
		matched = slices.DeleteFunc(matched, func(c *storedCookie) bool { return c.SameSite != http.SameSiteNoneMode })
	}
	parts := make([]string, len(matched))
	for i, c := range matched {
		parts[i] = c.Name + "=" + c.Value
	}
	return strings.Join(parts, "; ")
}

// SetDocumentCookie parses and stores a cookie assigned via document.cookie.
// Per RFC 6265 / HTML, HttpOnly cookies cannot be created or overwritten by JS.
func (j *CookieJar) SetDocumentCookie(u *url.URL, partition, raw string, sameSite bool) {
	if j == nil || u == nil {
		return
	}
	c := parseSetCookieString(raw)
	if c == nil || c.Name == "" || !sameSite && c.SameSite != http.SameSiteNoneMode {
		return
	}
	c.HttpOnly = false
	j.mu.Lock()
	defer j.mu.Unlock()
	j.storeOneLocked(u, c, true, partition)
}

// parseExpires reads the date of a cookie in the ways that servers write it, more
// than net/http knows. It is zero if there is none.
func parseExpires(s string) time.Time {
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC, "Mon, 02-Jan-2006 15:04:05 MST", "Mon, 02 Jan 2006 15:04:05", "Mon, 02-Jan-2006 15:04:05", "Mon, 2 Jan 2006 15:04:05 MST"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t
		}
	}
	return time.Time{}
}

// A cookie is at most this long, name and value, and lives at most so long.
const (
	maxCookie    = 4096
	maxCookieAge = 400 * 24 * time.Hour
)

func (j *CookieJar) storeOneLocked(u *url.URL, c *http.Cookie, fromJS bool, partition string) {
	if c != nil && c.Expires.IsZero() && c.RawExpires != "" {
		known := *c
		known.Expires = parseExpires(c.RawExpires)
		c = &known
	}
	if c == nil || c.Name == "" || len(c.Name)+len(c.Value) > maxCookie || strings.ContainsFunc(c.Name+c.Value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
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
		// Not for all sites under a public suffix, such as co.uk or github.io.
		// A host that is one keeps the cookie to itself.
		switch {
		case !publicSuffix(rawDom):
			domain, hostOnly = rawDom, false
		case rawDom != host:
			return
		}
	}

	// Path defaulting.
	path := strings.TrimSpace(c.Path)
	if path == "" || !strings.HasPrefix(path, "/") {
		path = defaultCookiePath(u.Path)
	}

	// Prefix rules (__Secure- and __Host-), SameSite=None; Secure (RFC 6265bis §5.3.7),
	// and CHIPS Partitioned; Secure.
	isSecureScheme := secure(u)
	if c.Secure && !isSecureScheme {
		return
	}
	if c.SameSite == http.SameSiteNoneMode && !c.Secure {
		return
	}
	if c.Partitioned && (!c.Secure || !isSecureScheme) {
		return
	}
	name := strings.ToLower(c.Name)
	if strings.HasPrefix(name, "__secure-") && !c.Secure {
		return
	}
	if strings.HasPrefix(name, "__host-") && (!c.Secure || c.Domain != "" || c.Path != "/") {
		return
	}

	// Who only sees http may not replace what came over TLS.
	if !isSecureScheme {
		for _, had := range j.cookies {
			if had.Secure && had.Name == c.Name && (domainMatches(domain, had.Domain) || domainMatches(had.Domain, domain)) && pathMatches(path, had.Path) {
				return
			}
		}
	}

	partKey := ""
	if c.Partitioned {
		if partition == "" {
			return // no partition to keep it in
		}
		partKey = partition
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

	if persistent && expires.After(now.Add(maxCookieAge)) {
		expires = now.Add(maxCookieAge)
	}

	if expired {
		delete(j.cookies, key)
		j.deleteDBLocked(key)
		return
	}

	// Each has a time of its own, for they are sent in that order.
	created := now
	if prev, ok := j.cookies[key]; ok {
		created = prev.Created
	} else if next := j.newest.Add(time.Millisecond); created.Before(next) && next.Sub(created) < time.Second {
		created = next
	}
	if created.After(j.newest) {
		j.newest = created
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

func (j *CookieJar) matchingLocked(u *url.URL, partition string, includeHTTPOnly bool) []*storedCookie {
	host := canonicalHost(u.Hostname())
	if host == "" {
		return nil
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	isHTTPS := secure(u)
	now := j.now()

	var matched []*storedCookie
	for _, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			continue
		}
		if c.HttpOnly && !includeHTTPOnly {
			continue
		}
		if c.PartitionKey != "" && c.PartitionKey != partition {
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

			PartitionKey: c.PartitionKey,
		})
	}
	if j.db == nil || c.PartitionKey != "" { // that table has no column for it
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
		_ = j.store.WebCookieDelete(context.Background(), k.domain, k.path, k.name, k.partitionKey)
	}
	if j.db == nil || k.partitionKey != "" {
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
				c.Expires = parseExpires(av)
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
