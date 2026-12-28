package cookies

import "net/url"

// ClearSite deletes the cookies of the site of u, on every host and path of
// it, HttpOnly ones too, as Chromium does for the header Clear-Site-Data. Of
// Partitioned cookies it deletes those of partition only. A page that others
// can change (http) can't ask for it.
func (j *CookieJar) ClearSite(u *url.URL, partition string) {
	if !Trusted(u) {
		return
	}
	site := RegistrableDomain(u.Hostname())
	if site == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.now()
	for k, c := range j.cookies {
		if RegistrableDomain(c.Domain) != site || c.PartitionKey != "" && c.PartitionKey != unlimited(partition) {
			continue
		}
		delete(j.cookies, k)
		j.deleteDBLocked(k)
		if !c.Persistent || c.Expires.After(now) {
			j.changedLocked(c, true)
		}
	}
}
