package cookies

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

// SetMode has the jar take its limits from m; nil is Chromium's.
func (j *CookieJar) SetMode(m *mode.Mode) {
	j.mu.Lock()
	j.mode = m
	j.mu.Unlock()
}

const (
	// safeFromPurge is how long ago a cookie was used at least that goes when
	// there are too many in all (kSafeFromGlobalPurgeDays).
	safeFromPurge = 30 * 24 * time.Hour
	// noted is how long a cookie's last use stands before another one is
	// noted (kDefaultAccessUpdateThresholdSeconds).
	noted = time.Minute
	// saveUsed is how often last uses are written (kCommitInterval of
	// sqlite_persistent_cookie_store.cc).
	saveUsed = 30 * time.Second
	// partitionBytes is how much a site may keep in one partition
	// (kPerPartitionDomainMaxCookieBytes).
	partitionBytes = 10240
)

// purgeRounds is which cookies of a site go first: how many of the priority
// stay, and whether those that are Secure do.
var purgeRounds = []struct {
	priority  settings.CookiePriority
	stay      int
	notSecure bool
}{
	{settings.CookieLow, 30, true},
	{settings.CookieLow, 30, false},
	{settings.CookieMedium, 50, true},
	{settings.CookieHigh, 70, true},
	{settings.CookieMedium, 50, false},
	{settings.CookieHigh, 70, false},
}

// limitLocked forgets cookies when the site of c has too many, or the jar:
// CookieMonster::GarbageCollect and GarbageCollectPartitionedCookies.
func (j *CookieJar) limitLocked(c *storedCookie) {
	most, site := j.mode.Int("cookies.per_domain"), siteOf(c.Domain)
	if most > 0 && c.PartitionKey != "" {
		mine := j.oldestLocked(func(o *storedCookie) bool { return o.PartitionKey == c.PartitionKey && siteOf(o.Domain) == site })
		bytes := 0
		for _, o := range mine {
			bytes += len(o.Name) + len(o.Value)
		}
		for len(mine) > most || bytes > partitionBytes {
			bytes -= len(mine[0].Name) + len(mine[0].Value)
			j.evictLocked(mine[0])
			mine = mine[1:]
		}
		return
	}
	if most > 0 && len(j.cookies) > most {
		mine := j.oldestLocked(func(o *storedCookie) bool { return o.PartitionKey == "" && siteOf(o.Domain) == site })
		if len(mine) > most {
			goal := len(mine) - (most - j.mode.Int("cookies.purged_per_domain"))
			for _, r := range purgeRounds {
				all, secure := 0, 0
				for _, o := range mine {
					if o.priority == r.priority {
						all++
						if o.Secure {
							secure++
						}
					}
				}
				may := all - r.stay
				if r.notSecure {
					may = all - max(secure, r.stay)
				}
				mine = slices.DeleteFunc(mine, func(o *storedCookie) bool {
					if goal <= 0 || may <= 0 || o.priority != r.priority || r.notSecure && o.Secure {
						return false
					}
					j.evictLocked(o)
					goal--
					may--
					return true
				})
			}
		}
	}
	if most := j.mode.Int("cookies.total"); most > 0 && len(j.cookies) > most {
		all := j.oldestLocked(func(o *storedCookie) bool { return o.PartitionKey == "" })
		if len(all) > most {
			goal := len(all) - (most - j.mode.Int("cookies.purged_total"))
			before := j.now().Add(-safeFromPurge).UnixMilli()
			for _, secure := range []bool{false, true} {
				for _, o := range all {
					if goal > 0 && o.Secure == secure && atomic.LoadInt64(&o.used) < before {
						j.evictLocked(o)
						goal--
					}
				}
			}
		}
	}
}

func (j *CookieJar) evictLocked(c *storedCookie) {
	delete(j.cookies, c.key())
	j.deleteDBLocked(c.key())
	j.changedLocked(c, true)
}

// oldestLocked has the cookies that are, used longest ago first. What has
// expired it forgets.
func (j *CookieJar) oldestLocked(is func(*storedCookie) bool) (out []*storedCookie) {
	now := j.now()
	for k, c := range j.cookies {
		if !is(c) {
			continue
		}
		if c.Persistent && !c.Expires.After(now) {
			delete(j.cookies, k)
			j.deleteDBLocked(k)
			continue
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b *storedCookie) int {
		return cmp.Or(cmp.Compare(atomic.LoadInt64(&a.used), atomic.LoadInt64(&b.used)), a.Created.Compare(b.Created), cmp.Compare(a.made, b.made), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// siteOf is what a domain's cookies are counted by: its registrable domain.
func siteOf(domain string) string {
	if net.ParseIP(domain) == nil {
		if d, err := publicsuffix.EffectiveTLDPlusOne(domain); err == nil {
			return d
		}
	}
	return domain
}

// usedNow notes that they were used. Readers share the jar's lock, so the
// times are atomic. The store has them half a minute later at most, or never
// if nothing is asked for after that.
func (j *CookieJar) usedNow(cs []*storedCookie) {
	at := j.now()
	now := at.UnixMilli()
	j.usedMu.Lock()
	for _, c := range cs {
		if now-atomic.LoadInt64(&c.used) < noted.Milliseconds() {
			continue
		}
		atomic.StoreInt64(&c.used, now)
		if j.store != nil && c.Persistent {
			if j.unsaved == nil {
				j.unsaved = map[cookieKey]*storedCookie{}
			}
			j.unsaved[c.key()] = c
		}
	}
	var rows []settings.WebCookie
	if len(j.unsaved) > 0 && at.Sub(j.saved) >= saveUsed {
		for k, c := range j.unsaved {
			row := k.row()
			row.LastAccessMS = atomic.LoadInt64(&c.used)
			rows = append(rows, row)
		}
		j.unsaved, j.saved = nil, at
	}
	j.usedMu.Unlock()
	if len(rows) > 0 {
		_ = j.store.WebCookiesUsed(context.Background(), rows)
	}
}

// row names the cookie in the store.
func (k cookieKey) row() settings.WebCookie {
	return settings.WebCookie{Domain: k.domain, Path: k.path, Name: k.name, PartitionKey: k.partitionKey, HostOnly: k.hostOnly}
}

// looksLike reports whether a script that watches c can't tell o from it.
func (c *storedCookie) looksLike(o *storedCookie) bool {
	return c.Value == o.Value && c.Secure == o.Secure && c.HttpOnly == o.HttpOnly && c.SameSite == o.SameSite &&
		c.Persistent == o.Persistent && c.Expires.Equal(o.Expires)
}

// priorityOf is what Parse has found of Priority=.
func priorityOf(c *http.Cookie) settings.CookiePriority {
	for _, a := range c.Unparsed {
		if k, v, _ := strings.Cut(a, "="); strings.EqualFold(k, "priority") {
			switch strings.ToLower(v) {
			case "low":
				return settings.CookieLow
			case "high":
				return settings.CookieHigh
			}
			return settings.CookieMedium
		}
	}
	return settings.CookieMedium
}

func sourceOf(u *url.URL, script bool, now time.Time) source {
	s := source{scheme: 1, port: 80, kind: 1, updated: now}
	if strings.EqualFold(u.Scheme, "https") {
		s.scheme, s.port = 2, 443
	}
	if n, err := strconv.Atoi(u.Port()); err == nil {
		s.port = n
	}
	if script {
		s.kind = 2
	}
	return s
}
