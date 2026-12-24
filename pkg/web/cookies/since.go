package cookies

import (
	"context"
	"time"

	"godeep/pkg/settings"
)

// ClearSince deletes the cookies made since t, or with the zero time all.
func (j *CookieJar) ClearSince(ctx context.Context, t time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	var gone []settings.WebCookie
	now := j.now()
	for k, c := range j.cookies {
		if c.Created.Before(t) {
			continue
		}
		delete(j.cookies, k)
		if j.store != nil && j.db == nil {
			gone = append(gone, k.row())
		} else {
			j.deleteDBLocked(k)
		}
		if !c.Persistent || c.Expires.After(now) {
			j.changedLocked(c, true)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return j.store.WebCookiesDelete(ctx, gone) // together: each alone takes a disk write
}

// HostsSince lists the hosts and domains that have cookies made since t.
func (j *CookieJar) HostsSince(t time.Time) []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	now := j.now()
	for _, c := range j.cookies {
		if !c.Created.Before(t) && (!c.Persistent || c.Expires.After(now)) && !seen[c.Domain] {
			seen[c.Domain] = true
			out = append(out, c.Domain)
		}
	}
	return out
}
