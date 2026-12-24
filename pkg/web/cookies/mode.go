package cookies

import (
	"cmp"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"

	"godeep/pkg/web/mode"
)

// SetMode has the jar take its limits from m; nil is Chromium's.
func (j *CookieJar) SetMode(m *mode.Mode) {
	j.mu.Lock()
	j.mode = m
	j.mu.Unlock()
}

// safeFromPurge is how new a cookie is that stays when there are too many in
// all (kSafeFromGlobalPurgeDays).
const safeFromPurge = 30 * 24 * time.Hour

// limitLocked forgets cookies, those that were used longest ago first, when
// the site of c has too many, or the jar: CookieMonster::GarbageCollect.
func (j *CookieJar) limitLocked(c *storedCookie) {
	if most := j.mode.Int("cookies.per_domain"); most > 0 && len(j.cookies) > most {
		site := siteOf(c.Domain)
		mine := j.oldestLocked(func(o *storedCookie) bool {
			return o.PartitionKey == c.PartitionKey && siteOf(o.Domain) == site
		})
		if len(mine) > most {
			// Of those that aren't Secure 50 stay, and then of those that are:
			// kDomainCookiesQuotaMedium. (Priority isn't kept here.)
			j.forgetLocked(mine, len(mine)-(most-j.mode.Int("cookies.purged_per_domain")), 50)
		}
	}
	if most := j.mode.Int("cookies.total"); most > 0 && len(j.cookies) > most {
		all := j.oldestLocked(func(*storedCookie) bool { return true })
		if len(all) > most {
			goal := len(all) - (most - j.mode.Int("cookies.purged_total"))
			safe := j.now().Add(-safeFromPurge)
			j.forgetLocked(slices.DeleteFunc(all, func(o *storedCookie) bool { return o.used > 0 || o.Created.After(safe) }), goal, 0)
		}
	}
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
		return cmp.Or(cmp.Compare(a.used, b.used), a.Created.Compare(b.Created), cmp.Compare(a.made, b.made), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// forgetLocked forgets goal of them, first of those that aren't Secure, and
// leaves the last few of each kind.
func (j *CookieJar) forgetLocked(from []*storedCookie, goal, few int) {
	for _, secure := range []bool{false, true} {
		left := 0
		for _, c := range from {
			if c.Secure == secure {
				left++
			}
		}
		for _, c := range from {
			if c.Secure != secure || goal <= 0 || left <= few {
				continue
			}
			k := cookieKey{domain: c.Domain, path: c.Path, name: c.Name, partitionKey: c.PartitionKey}
			delete(j.cookies, k)
			j.deleteDBLocked(k)
			j.changedLocked(c, true)
			goal--
			left--
		}
	}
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
// count is an atomic one.
func (j *CookieJar) usedNow(cs []*storedCookie) {
	n := j.uses.Add(1)
	for _, c := range cs {
		atomic.StoreUint64(&c.used, n)
	}
}
