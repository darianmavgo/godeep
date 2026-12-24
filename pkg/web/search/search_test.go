package search

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTables(t *testing.T) {
	keys := func(list []Engine) string {
		var s []string
		for _, e := range list {
			if e.Key == "" || e.ID == 0 || e.Name == "" || !strings.Contains(e.Search, "{searchTerms}") {
				t.Errorf("%+v", e)
			}
			s = append(s, e.Key)
		}
		return strings.Join(s, " ")
	}
	for c := range load().countries {
		if list := keys(For(c)); list == "" {
			t.Errorf("%s has no engines", c)
		}
	}
	for c, want := range map[string]string{
		"US": "google duckduckgo brave bing ecosia", "us": "google duckduckgo brave bing ecosia", "PR": "google duckduckgo brave bing ecosia",
		"DE": "google duckduckgo brave ecosia perplexity bing startpage yahoo_de",
	} {
		if got := keys(For(c)); got != want {
			t.Errorf("%s: %s", c, got)
		}
	}
	if keys(For("")) != keys(For("ZZ")) || keys(For("XX")) != keys(For("ZZ")) {
		t.Error("an unknown country has another list than ZZ")
	}
	if Default("US").Key != "google" || Default("CN").Key != "google" || Default("").Key != "google" {
		t.Error(Default("US"), Default("CN"), Default(""))
	}
}

// The parts and their order are Chromium 162's (autocomplete_provider_unittest.cc
// has gs_lcrp=EgZjaHJvbWXSAQgyNDU2ajBqMA for a search without suggestions).
func TestURL(t *testing.T) {
	google := Default("US")
	got := google.URL("a b&c (d)", By{Page: OnNewTab, Took: 2456 * time.Millisecond})
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	stats := u.Query().Get("gs_lcrp")
	want := "https://www.google.com/search?q=a+b%26c+(d)&oq=a+b%26c+(d)&gs_lcrp=" + stats + "&sourceid=chrome&source=chrome.ob&ie=UTF-8"
	if got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	b, err := base64.RawURLEncoding.DecodeString(stats)
	if want := "\x12\x06chrome2\x06\x08\x00\x10E\x189\xd2\x01\x082456j0j7\xa8\x02\x00\xb0\x02\x00"; err != nil || string(b) != want {
		t.Errorf("%q, %v\nwant %q", b, err, want)
	}
	if google.Words(u) != "a b&c (d)" {
		t.Error(google.Words(u))
	}
	if u, _ := url.Parse("https://www.google.com/search?q=cats&oq=ca"); google.Words(u) != "cats" {
		t.Error(google.Words(u))
	}
	for key, want := range map[string]string{
		"duckduckgo": "https://duckduckgo.com/?q=a+b",
		"bing":       "https://www.bing.com/search?q=a+b",
		"baidu":      "https://www.baidu.com/#ie=UTF-8&wd=a%20b",
		"yandex_ru":  "https://yandex.ru/search/?text=a+b&",
		"yahoo":      "https://search.yahoo.com/search?ei=UTF-8&fr=crmas_sfp&p=a+b",
	} {
		e, ok := ByKey(key)
		if got := e.URL("a b", By{}); !ok || got != want {
			t.Errorf("%s: %s, want %s", key, got, want)
		}
	}
	for _, e := range load().engines {
		if got := e.URL("x", By{}); strings.ContainsAny(got, "{}") {
			t.Errorf("%s: %s", e.Key, got)
		}
	}
	other, _ := url.Parse("https://www.google.com/maps?q=x")
	if google.Words(other) != "" {
		t.Error("another page of the engine's counts as results")
	}
}
