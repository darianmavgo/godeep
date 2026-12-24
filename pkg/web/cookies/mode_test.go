package cookies

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"godeep/pkg/web/mode"
)

// Chromium's limits: past 180 cookies of a site 30 go, first those that are
// not Secure and were used longest ago, and other sites keep theirs.
func TestSiteLimit(t *testing.T) {
	for _, name := range []string{mode.Default, "native"} {
		m, err := mode.Builtin().Mode(name, "windows")
		if err != nil {
			t.Fatal(err)
		}
		j := NewCookieJar()
		j.SetMode(m)
		at, _ := url.Parse("https://www.shop.test/")
		old, _ := url.Parse("https://shop.test/only")
		other, _ := url.Parse("https://other.test/")
		j.SetCookies(other, []*http.Cookie{{Name: "theirs", Value: "1"}})
		j.SetCookies(at, []*http.Cookie{{Name: "safe", Value: "1", Secure: true}})
		j.SetCookies(old, []*http.Cookie{{Name: "used", Value: "1", Path: "/only"}})
		for i := range 178 {
			j.SetCookies(at, []*http.Cookie{{Name: fmt.Sprint("c", i), Value: "1"}})
		}
		if j.Count() != 181 {
			t.Fatalf("%s: %d before there are too many", name, j.Count())
		}
		j.Cookies(old) // now it is no longer the oldest
		j.SetCookies(at, []*http.Cookie{{Name: "last", Value: "1"}})
		want := 182
		if m.Int("cookies.per_domain") > 0 {
			want = 1 + m.Int("cookies.per_domain") - m.Int("cookies.purged_per_domain")
		}
		if j.Count() != want {
			t.Errorf("%s: %d cookies are left, want %d", name, j.Count(), want)
		}
		has := map[string]bool{}
		for _, u := range []*url.URL{at, old, other} {
			for _, c := range j.Cookies(u) {
				has[c.Name] = true
			}
		}
		for _, n := range []string{"theirs", "safe", "used", "last"} {
			if !has[n] {
				t.Errorf("%s: %s is gone", name, n)
			}
		}
		if want < 182 && has["c0"] {
			t.Errorf("%s: the oldest one is still there", name)
		}
	}
}
