package debuglog

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.example":                                         "https://a.example/",
		"https://a.example/p/q?name=secret&x&y=#frag":               "https://a.example/p/q?name=(6)&x&y=(0)",
		"https://u:pw@a.example/":                                   "https://a.example/",
		"https://a.example/me@b.example/x":                          "https://a.example/(12)/x",
		"https://a.example/t/abcdefgh12345678ijkl":                  "https://a.example/t/(20)",
		"https://a.example/?abcdefghijklmnopqrstuvwxyz0123456789=1": "https://a.example/?(36)=(1)",
		"http://localhost:80/a?b=c":                                 "http://localhost:80/a?b=c",
		"data:text/plain,secret":                                    "data:",
		"about:blank":                                               "about:blank",
	} {
		if got := AddressOf(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestText(t *testing.T) {
	const far = "https://a.example/"
	for in, want := range map[string]string{
		"hello\n world":                              "hello world",
		"mail me@b.example now":                      "mail (12) now",
		"code 123 456 for you":                       "code (7) for you",
		"see https://b.example/?t=secret":            "see https://b.example/?t=(6)",
		"token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9": "token (36)",
	} {
		if got := Text(far, in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := Text("http://localhost/", "me@b.example"); got != "me@b.example" {
		t.Error(got)
	}
}

// No value that could be a secret is in a log, unless it is told to have them.
func TestSecrets(t *testing.T) {
	u, _ := url.Parse("https://a.example/in?token=hunter2")
	h := http.Header{"Cookie": {"sid=hunter2; b=hunter2"}, "Authorization": {"Bearer hunter2"}, "X-Csrf": {"hunter2"},
		"Referer": {"https://a.example/?q=hunter2"}, "Accept": {"*/*"}}
	for _, whole := range []bool{false, true} {
		var b strings.Builder
		l := New(&b, "test")
		if whole {
			l.WithSecrets()
		}
		l.Add(Request, "GET "+Address(u), append(Sent(u, h), l.Secret("address", u.String())...)...)
		if got := strings.Contains(b.String(), "hunter2"); got != whole {
			t.Errorf("secrets %v: %s", whole, b.String())
		}
		if !strings.Contains(b.String(), `"cookie":"b sid"`) || !strings.Contains(b.String(), `"accept":"*/*"`) {
			t.Error(b.String())
		}
	}
}

func TestLog(t *testing.T) {
	var none *Log
	none.Add(Load, "x")
	if none.On() || none.Err() != nil || none.Secret("a", "b") != nil {
		t.Error("a nil log isn't off")
	}
	var b strings.Builder
	l := New(&b, "test 1")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { l.Add(Cookie, "a; b", "why", "", "result", "kept") })
	}
	wg.Wait()
	got, err := Read(strings.NewReader(b.String()))
	if err != nil || len(got) != 9 || got[0].What != Version || got[0].Where != "test 1" || !reflect.DeepEqual(got[8].Facts, map[string]string{"result": "kept"}) {
		t.Errorf("%v %+v", err, got)
	}
}
