package cookies

import (
	"net/http"
	"net/url"
	"testing"
)

// A client that restricts a site keeps the cookies of others from its pages, and from no
// other site's.
func TestRestrict(t *testing.T) {
	at := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	shop, news, ads := at("https://shop.test/"), at("https://news.test/"), at("https://ads.test/")
	j := NewCookieJar()
	inShop, inNews := PartitionKey(shop, ads, true), PartitionKey(news, ads, true)
	j.SetCookiesInPartition(ads, inShop, []*http.Cookie{{Name: "a", Value: "1", Secure: true, SameSite: http.SameSiteNoneMode}})
	see := func(what, wantShop, wantNews string) {
		t.Helper()
		if s, n := j.DocumentCookie(ads, inShop), j.DocumentCookie(ads, inNews); s != wantShop || n != wantNews {
			t.Errorf("%s: %q in the shop and %q in the news, want %q and %q", what, s, n, wantShop, wantNews)
		}
	}
	see("at first", "a=1", "a=1")
	j.Restrict("client", shop)
	see("restricted", "", "a=1")
	j.SetDocumentCookie(ads, inShop, "a=2; Secure; SameSite=None")
	j.Restrict("client", news)
	see("at another site", "a=1", "")
	j.Restrict("client", nil)
	see("taken back", "a=1", "a=1")
}
