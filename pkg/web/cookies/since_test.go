package cookies

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"
)

func TestClearSince(t *testing.T) {
	j := NewCookieJar()
	set := func(host, name string, made time.Time) {
		u := &url.URL{Scheme: "https", Host: host, Path: "/"}
		j.SetCookies(u, []*http.Cookie{{Name: name, Value: "1", MaxAge: 3600, HttpOnly: true}})
		for _, c := range j.cookies {
			if c.Domain == host && c.Name == name {
				c.Created = made
			}
		}
	}
	now := time.Now()
	set("a.test", "new", now)
	set("a.test", "old", now.Add(-2*time.Hour))
	set("b.test", "old", now.Add(-2*time.Hour))
	hour := now.Add(-time.Hour)
	if got := j.HostsSince(hour); !slices.Equal(got, []string{"a.test"}) {
		t.Errorf("of the last hour: %q", got)
	}
	if err := j.ClearSince(t.Context(), hour); err != nil {
		t.Fatal(err)
	}
	if got := j.HostsSince(time.Time{}); len(got) != 2 || j.Count() != 2 {
		t.Errorf("left are %d cookies of %q", j.Count(), got)
	}
	if err := j.ClearSince(t.Context(), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if j.Count() != 0 {
		t.Errorf("%d are left", j.Count())
	}
}
