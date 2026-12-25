package cookies

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func at(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestParse compares with what Chrome keeps of a Set-Cookie line.
func TestParse(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{`a=b`, "a=b"},
		{`a="b c, d"; Path=/`, `a="b c, d"`},
		{`a=1"2`, `a=1"2`},
		{` a = b=c ; Secure`, "a=b=c"},
		{`a=`, "a="},
		{`alone`, "alone"},
		{`=v`, "v"},
		{`a=é`, "a=é"},
		{`a={"x":1,"y":"z\\"}`, `a={"x":1,"y":"z\\"}`},
		{"a=b\tc", "none"},
		{"a\tb=c", "none"},
		{"\ta\t=\tb\t;\tPath=/", "a=b"},
		{"a=b; Path=/\tx", "none"},
		{"a=b; x\ty=z", "none"},
		{"a=b\x01c", "none"},
		{"", "none"},
		{"=", "none"},
		{"=__Secure-x=1", "none"},
		{"__HOST-x", "none"},
		{"a=" + strings.Repeat("x", 4095), "a=" + strings.Repeat("x", 4095)},
		{"a=" + strings.Repeat("x", 4096), "none"},
	} {
		got := "none"
		if p := Parse(c.line); p != nil {
			got = Pair(p)
		}
		if got != c.want {
			t.Errorf("%.40q: %.40q, want %.40q", c.line, got, c.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(`a="b"; Max-Age=-1; Expires=Thu, 01 Jan 1970 00:00:00 GMT; SameSite=None; Secure`)
	f.Fuzz(func(t *testing.T, line string) {
		c := Parse(line)
		if c == nil || c.Name == "" && strings.Contains(c.Value, "=") { // which is sent as if it had a name
			return
		}
		if again := Parse(Pair(c)); again == nil || again.Name != c.Name || again.Value != c.Value {
			t.Errorf("%q: %q=%q, and then %+v", line, c.Name, c.Value, again)
		}
	})
}

func TestRules(t *testing.T) {
	const page = "https://shop.example.com/a/b"
	for _, c := range []struct {
		where, line string
		script      bool
		want        string
	}{
		{page, "__secure-a=1", false, ""},
		{page, "__secure-a=1; Secure", false, "__secure-a=1"},
		{page, "__Host-a=1; Secure; Path=/", false, "__Host-a=1"},
		{page, "__Host-a=1; Secure", false, ""},
		{page, "__Http-a=1; Secure; HttpOnly", false, "__Http-a=1"},
		{page, "__Http-a=1; Secure", true, ""},
		{page, "a=1; HttpOnly", true, ""},
		{"http://localhost/", "a=1; Secure", false, "a=1"},
		{"http://example.com/", "a=1; Secure", false, ""},
		{page, "a=1; SameSite=None", false, ""},
	} {
		j, u := NewCookieJar(), at(t, c.where)
		key := PartitionKey(u, u, false)
		if c.script {
			j.SetDocumentCookie(u, key, c.line)
		} else {
			j.SetCookies(u, FromHeader(http.Header{"Set-Cookie": {c.line}}))
		}
		got := ""
		for _, o := range j.Cookies(u) {
			got += Pair(o)
		}
		if got != c.want {
			t.Errorf("%s at %s: %q, want %q", c.line, c.where, got, c.want)
		}
	}
}

// A frame of another site has only what is for all sites.
func TestOtherSite(t *testing.T) {
	j, u, top := NewCookieJar(), at(t, "https://ads.example/x"), at(t, "https://news.example.org/")
	inside, own := PartitionKey(top, u, true), PartitionKey(u, u, false)
	lines := http.Header{"Set-Cookie": {"strict=1; SameSite=Strict", "lax=1; SameSite=Lax", "unsaid=1", "none=1; SameSite=None; Secure"}}
	j.SetCookiesInPartition(u, inside, FromHeader(lines))
	if got := j.DocumentCookie(u, own); got != "none=1" {
		t.Errorf("set inside: %q", got)
	}
	j.SetCookiesInPartition(u, own, FromHeader(lines))
	if got := j.DocumentCookie(u, own); got != "none=1; strict=1; lax=1; unsaid=1" {
		t.Errorf("own page: %q", got)
	}
	if got := j.DocumentCookie(u, inside); got != "none=1" {
		t.Errorf("read inside: %q", got)
	}
	if got := j.CookiesInPartition(u, inside, false, false, http.MethodGet); len(got) != 1 || got[0].Name != "none" {
		t.Errorf("sent from inside: %v", got)
	}
}

func TestWatch(t *testing.T) {
	j, u := NewCookieJar(), at(t, "https://example.com/a/")
	key := PartitionKey(u, u, false)
	var got []string
	stop := j.Watch(key, func(_ string, readable func(*url.URL) bool) bool { return readable(u) }, func(c Change) {
		s := c.Name + "=" + c.Value
		if c.Deleted {
			s = "-" + c.Name
		}
		got = append(got, s)
	})
	for _, line := range []string{"a=1", "a=1", "a=2", "secret=1; HttpOnly", "other=1; Path=/b", "gone=1; Max-Age=0", "a=2; SameSite=Lax", "a=; Max-Age=0"} {
		j.SetCookies(u, FromHeader(http.Header{"Set-Cookie": {line}}))
	}
	stop()
	j.SetCookies(u, FromHeader(http.Header{"Set-Cookie": {"late=1"}}))
	if s := strings.Join(got, " "); s != "a=1 a=2 a=2 -a" {
		t.Errorf("told of %q", s)
	}
}

// A cookie's end is by the server's clock.
func TestServerClock(t *testing.T) {
	at := time.Now().Add(-48 * time.Hour).UTC()
	line := "a=1; Expires=" + at.Add(time.Hour).Format(http.TimeFormat)
	c := FromHeader(http.Header{"Date": {at.Format(http.TimeFormat)}, "Set-Cookie": {line, "b=2", "c=3; Max-Age=60"}})
	if len(c) != 3 {
		t.Fatal(c)
	}
	if left := time.Until(c[0].Expires); left < 59*time.Minute || left > 61*time.Minute {
		t.Errorf("a has %v left, not an hour", left)
	}
	if !c[1].Expires.IsZero() || c[2].MaxAge != 60 {
		t.Errorf("%v, %v", c[1], c[2])
	}
	if c := FromHeader(http.Header{"Set-Cookie": {line}}); time.Until(c[0].Expires) > 0 {
		t.Errorf("without a Date a has %v left", time.Until(c[0].Expires))
	}
}
