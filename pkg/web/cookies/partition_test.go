package cookies

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/mode"
)

func TestPartitionKey(t *testing.T) {
	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for _, c := range []struct {
		top, u string
		cross  bool
		want   string
	}{
		{"https://www.shop.test/a", "https://api.shop.test/", false, "https://shop.test"},
		{"https://shop.test/", "https://widget.test/", false, "https://shop.test cross-site"},
		{"https://shop.test/", "https://shop.test/", true, "https://shop.test cross-site"},
		{"http://shop.test/", "https://shop.test/", false, "http://shop.test cross-site"},
		{"https://a.shop.co.uk/", "https://b.shop.co.uk/", false, "https://shop.co.uk"},
		{"https://one.github.io/", "https://two.github.io/", false, "https://one.github.io cross-site"},
		{"https://127.0.0.1:8443/", "https://127.0.0.1/", false, "https://127.0.0.1"},
		{"chrome://newtab/", "https://widget.test/", false, ""},
		{"file:///x.html", "https://widget.test/", false, ""},
	} {
		if got := PartitionKey(parse(c.top), parse(c.u), c.cross); got != c.want {
			t.Errorf("PartitionKey(%s, %s, %v) = %q, want %q", c.top, c.u, c.cross, got, c.want)
		}
	}
	if got := PartitionKey(nil, parse("https://widget.test/"), false); got != "" {
		t.Errorf("without a page: %q", got)
	}
}

// Partitioned cookies are still partitioned after a restart, next to one of
// the same name that is not.
func TestPartitionsAreSaved(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	u, _ := url.Parse("https://widget.test/")
	const a, b = "https://a.test cross-site", "https://b.test cross-site"
	open := func() *CookieJar {
		t.Helper()
		j, err := OpenCookieJarStore(t.Context(), st)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	set := func(j *CookieJar, partition, value string, maxAge int) {
		j.SetCookiesInPartition(u, partition, []*http.Cookie{{Name: "sid", Value: value, MaxAge: maxAge,
			Secure: true, SameSite: http.SameSiteNoneMode, Partitioned: partition != ""}})
	}
	check := func(j *CookieJar, partition string, want ...string) {
		t.Helper()
		got := map[string]bool{}
		for _, c := range j.CookiesInPartition(u, partition, false, false, http.MethodGet) {
			got[c.Value] = true
		}
		ok := len(got) == len(want)
		for _, v := range want {
			ok = ok && got[v]
		}
		if !ok {
			t.Errorf("in %q: got %v, want %v", partition, got, want)
		}
	}
	j := open()
	set(j, a, "in-a", 3600)
	set(j, b, "in-b", 3600)
	set(j, "", "plain", 3600)
	j = open()
	check(j, a, "in-a", "plain")
	check(j, b, "in-b", "plain")
	check(j, "https://c.test cross-site", "plain")
	check(j, "", "plain")
	set(j, a, "", -1) // the server deletes it
	set(j, b, "new-b", 3600)
	j = open()
	check(j, a, "plain")
	check(j, b, "new-b", "plain")

	// A page that has no partition can't keep one.
	j.SetCookiesInPartition(u, "", []*http.Cookie{{Name: "x", Value: "x", Secure: true, Partitioned: true}})
	check(j, "", "plain")
}

// Without third-party cookies, only Partitioned ones are in other sites' pages.
func TestThirdPartyCookies(t *testing.T) {
	u, _ := url.Parse("https://widget.test/")
	const other = "https://shop.test cross-site"
	for _, c := range []struct {
		how       string
		incognito bool
		blocked   bool
	}{{"0", true, false}, {"1", false, true}, {"2", false, false}, {"2", true, true}} {
		j := NewCookieJar()
		if j.SetMode((*mode.Mode)(nil).With(thirdParty, c.how)); c.incognito {
			j.Incognito()
		}
		j.SetCookies(u, []*http.Cookie{{Name: "own", Value: "1", Secure: true, SameSite: http.SameSiteNoneMode}})
		j.SetCookiesInPartition(u, other, []*http.Cookie{
			{Name: "third", Value: "1", Secure: true, SameSite: http.SameSiteNoneMode},
			{Name: "part", Value: "1", Secure: true, SameSite: http.SameSiteNoneMode, Partitioned: true}})
		want, own := "own=1; third=1; part=1", "own=1; third=1"
		if c.blocked {
			want, own = "part=1", "own=1"
		}
		if got := j.DocumentCookie(u, other); got != want || j.BlocksThirdParty() != c.blocked {
			t.Errorf("%+v: %q in another site's page, want %q", c, got, want)
		}
		if got := j.DocumentCookie(u, PartitionKey(u, u, false)); got != own {
			t.Errorf("%+v: %q in its own page, want %q", c, got, own)
		}
		if got := len(j.CookiesInPartition(u, other, false, false, http.MethodGet)); got != strings.Count(want, "=") {
			t.Errorf("%+v: %d are sent", c, got)
		}
	}
}

func TestSitePermissionCookiesBlock(t *testing.T) {
	u, _ := url.Parse("https://first.test/")
	part := PartitionKey(u, u, false)
	j := NewCookieJar()
	j.SetMode((*mode.Mode)(nil).With(siteCookies, "allow"))
	j.SetCookies(u, []*http.Cookie{{Name: "a", Value: "1", Secure: true}})
	if got := j.DocumentCookie(u, part); got != "a=1" {
		t.Fatalf("allow: got %q, want a=1", got)
	}
	j.SetMode((*mode.Mode)(nil).With(siteCookies, "block"))
	j.SetCookies(u, []*http.Cookie{{Name: "b", Value: "2", Secure: true}})
	if got := j.DocumentCookie(u, part); got != "" {
		t.Fatalf("block read: got %q, want empty", got)
	}
	if got := len(j.CookiesInPartition(u, part, false, false, http.MethodGet)); got != 0 {
		t.Fatalf("block send: got %d cookies, want 0", got)
	}
	// Re-allowing shows 'a' is still stored and 'b' was rejected while blocked.
	j.SetMode((*mode.Mode)(nil).With(siteCookies, "allow"))
	if got := j.DocumentCookie(u, part); got != "a=1" {
		t.Fatalf("after re-allow: got %q, want a=1", got)
	}
}

