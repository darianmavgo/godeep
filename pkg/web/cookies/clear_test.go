package cookies

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestClearSite(t *testing.T) {
	j := NewCookieJar()
	set := func(from, partition string, lines ...string) {
		for _, l := range lines {
			j.SetCookiesInPartition(at(t, from), partition, []*http.Cookie{Parse(l)})
		}
	}
	const own, other = "https://shop.test", "https://news.test cross-site"
	set("https://shop.test/", own, "a=1; Path=/", "h=1; Path=/; HttpOnly", "wide=1; Domain=shop.test; Path=/")
	set("https://login.shop.test/deep/", own, "deep=1")
	set("https://shop.test/", other, "part=1; Secure; SameSite=None; Partitioned; Path=/")
	set("https://othershop.test/", "https://othershop.test", "o=1; Path=/")
	told := 0
	defer j.Watch(own, func(string, func(*url.URL) bool) bool { return true }, func(c Change) {
		if c.Deleted {
			told++
		}
	})()

	j.ClearSite(at(t, "http://shop.test/"), own) // http may not
	if n := j.Count(); n != 6 {
		t.Fatalf("%d cookies after http asked, want 6", n)
	}
	j.ClearSite(at(t, "https://www.shop.test/x"), own)
	var left []string
	for _, c := range j.cookies {
		left = append(left, c.Name)
	}
	if got := strings.Join(left, " "); got != "part o" && got != "o part" {
		t.Errorf("left: %q, want the other site's and the other partition's", got)
	}
	if told == 0 {
		t.Error("nobody was told")
	}
	j.ClearSite(at(t, "https://shop.test/"), other)
	if n := j.Count(); n != 1 {
		t.Errorf("%d cookies left, want 1", n)
	}
}
