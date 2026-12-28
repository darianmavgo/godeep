package cookies

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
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
		now := time.Unix(1_800_000_000, 0)
		j.now = func() time.Time { return now }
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
		now = now.Add(2 * time.Minute) // a use within a minute isn't noted
		j.Cookies(old)                 // now it is no longer the oldest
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

// Which cookies go: by priority, then by last use, as cookie_monster.cc has it.
func TestPriorities(t *testing.T) {
	j := NewCookieJar()
	now := time.Unix(1_800_000_000, 0)
	j.now = func() time.Time { return now }
	at, _ := url.Parse("https://shop.test/")
	set := func(line string) {
		t.Helper()
		now = now.Add(time.Second)
		j.SetCookiesInPartition(at, "https://top.test cross-site", []*http.Cookie{Parse(line)})
	}
	count := func() map[string]int {
		out := map[string]int{}
		for k := range j.cookies {
			out[k.name[:2]]++
		}
		return out
	}
	const any = "; SameSite=None; Secure"
	for i := range 60 {
		set(fmt.Sprintf("hi%d=1; Priority=High%s", i, any))
		set(fmt.Sprintf("me%d=1%s", i, any))
	}
	for i := range 60 {
		set(fmt.Sprintf("lo%d=1; priority=LOW%s", i, any))
	}
	set("me60=1; Priority=what" + any)
	// 181 are too many, so that 31 go: 30 of low priority, which has 30 to
	// keep, then of the others by their own shares.
	if got := count(); got["lo"] != 30 || got["me"] != 60 || got["hi"] != 60 {
		t.Errorf("%v are left", got)
	}
	for k := range j.cookies {
		if k.name == "lo0" || k.name == "lo29" {
			t.Errorf("%s is still there", k.name)
		}
	}

	// In a partition a site has 10240 bytes, whatever the priority.
	for i := range 12 {
		set(fmt.Sprintf("pa%d=%s; Priority=High; Partitioned%s", i, strings.Repeat("x", 997), any))
	}
	if got := count(); got["pa"] != 10 {
		t.Errorf("the partition has %v", got)
	}
}

// A cookie with another value is a new one, that of a host is not that of its
// domain, and the store has the last use and the source.
func TestCookiesAsChromiumKeepsThem(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	st := settings.Open(memfs.New("GODEEPDATA"))
	j := NewCookieJar()
	j.now = func() time.Time { return now }
	if err := j.AttachStore(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	at, _ := url.Parse("https://shop.test:8443/")
	set := func(lines ...string) {
		for _, l := range lines {
			now = now.Add(time.Second)
			j.SetCookies(at, []*http.Cookie{Parse(l)})
		}
	}
	sees := func(j *CookieJar, want string) {
		t.Helper()
		if got := j.DocumentCookie(at, ""); got != want {
			t.Errorf("the page has %q, want %q", got, want)
		}
	}
	set("a=1; Max-Age=9000", "b=1; Max-Age=9000; Priority=High", "c=1; Max-Age=9000")
	set("a=1; Max-Age=9999", "b=2; Max-Age=9000; Priority=High")
	sees(j, "a=1; c=1; b=2")
	set("a=3; Max-Age=9000; Domain=shop.test")
	sees(j, "a=1; c=1; b=2; a=3")
	set("a=; Max-Age=0; Domain=shop.test")
	sees(j, "a=1; c=1; b=2")
	set("a=3; Max-Age=9000; Domain=shop.test")

	now = now.Add(10 * time.Minute)
	sees(j, "a=1; c=1; b=2; a=3")
	used := now.UnixMilli()
	next := NewCookieJar()
	next.now = j.now
	if err := next.AttachStore(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	sees(next, "a=1; c=1; b=2; a=3")
	for k, c := range next.cookies {
		if c.used != used || c.source.port != 8443 || c.source.scheme != 2 || c.source.kind != 1 || (c.priority == settings.CookieHigh) != (k.name == "b") {
			t.Errorf("%s after a restart: used %d (want %d), %+v, priority %d", k.name, c.used, used, c.source, c.priority)
		}
	}
}
