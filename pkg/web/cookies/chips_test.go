package cookies

import (
	"net/http"
	"net/url"
	"testing"
)

func TestCHIPSPartitionedCookiesIsolation(t *testing.T) {
	jar := NewCookieJar()
	u, _ := url.Parse("https://embed.example/widget")

	// Partitioned without Secure must be rejected.
	jar.SetCookiesForSite(u, "https://site-a.test", []*http.Cookie{
		{Name: "bad", Value: "1", Partitioned: true, Secure: false, SameSite: http.SameSiteNoneMode},
	})
	if got := jar.CookiesForRequestWithSite(u, "https://site-a.test", false, false, "GET"); len(got) != 0 {
		t.Fatalf("expected insecure partitioned cookie to be rejected, got %+v", got)
	}

	// Partitioned + Secure cookie set under site-a must NOT leak to site-b.
	jar.SetCookiesForSite(u, "https://site-a.test", []*http.Cookie{
		{Name: "sid", Value: "fromA", Partitioned: true, Secure: true, SameSite: http.SameSiteNoneMode},
	})
	jar.SetCookiesForSite(u, "https://site-b.test", []*http.Cookie{
		{Name: "sid", Value: "fromB", Partitioned: true, Secure: true, SameSite: http.SameSiteNoneMode},
	})

	gotA := jar.CookiesForRequestWithSite(u, "https://site-a.test", false, false, "GET")
	if len(gotA) != 1 || gotA[0].Value != "fromA" {
		t.Fatalf("site-a got %+v, want fromA", gotA)
	}
	gotB := jar.CookiesForRequestWithSite(u, "https://site-b.test", false, false, "GET")
	if len(gotB) != 1 || gotB[0].Value != "fromB" {
		t.Fatalf("site-b got %+v, want fromB", gotB)
	}
	gotC := jar.CookiesForRequestWithSite(u, "https://site-c.test", false, false, "GET")
	if len(gotC) != 0 {
		t.Fatalf("site-c should receive 0 partitioned cookies, got %+v", gotC)
	}
}
