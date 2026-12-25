package cookies

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxCookie    = 4096 // bytes of a name with its value
	maxAttribute = 1024 // of the value of an attribute
	// longest is how long a cookie is kept at most.
	longest = 400 * 24 * time.Hour
)

// Parse reads the value of a Set-Cookie header, or what a script gives to
// document.cookie, as RFC 6265bis and Chromium do: a value keeps its quotes
// and may hold any character but the control characters, and a cookie may have
// no name. Tabs around a part are left out, one inside refuses the cookie. net/http drops such cookies. It returns nil if there is no cookie.
func Parse(line string) *http.Cookie {
	for i := 0; i < len(line); i++ {
		if c := line[i]; c < ' ' && c != '\t' || c == 0x7f {
			return nil
		}
	}
	first, rest, _ := strings.Cut(line, ";")
	name, value, named := strings.Cut(first, "=")
	if !named {
		name, value = "", first
	}
	c := &http.Cookie{Name: trim(name), Value: trim(value)}
	if !storable(c.Name, c.Value) {
		return nil
	}
	for rest != "" {
		var attr string
		attr, rest, _ = strings.Cut(rest, ";")
		k, v, _ := strings.Cut(attr, "=")
		k, v = strings.ToLower(trim(k)), trim(v)
		if strings.Contains(k+v, "\t") {
			return nil
		}
		if len(v) > maxAttribute {
			continue
		}
		switch k {
		case "domain":
			c.Domain = v
		case "path":
			c.Path = v
		case "max-age":
			if n, ok := seconds(v); ok {
				c.MaxAge = n
			}
		case "expires":
			c.Expires = parseExpires(v)
		case "secure":
			c.Secure = true
		case "httponly":
			c.HttpOnly = true
		case "partitioned":
			c.Partitioned = true
		case "priority":
			c.Unparsed = []string{"priority=" + v} // the last one counts; see priorityOf
		case "samesite":
			c.SameSite = map[string]http.SameSite{"lax": http.SameSiteLaxMode, "strict": http.SameSiteStrictMode, "none": http.SameSiteNoneMode}[strings.ToLower(v)]
		}
	}
	return c
}

// FromHeader returns the cookies that an answer sets. When they expire is by the
// server's clock, which its Date tells, as in Chromium (ParseExpiration).
func FromHeader(h http.Header) (out []*http.Cookie) {
	var ahead time.Duration // this computer's clock before the server's
	if at, err := http.ParseTime(h.Get("Date")); err == nil {
		ahead = time.Since(at)
	}
	for _, line := range h["Set-Cookie"] {
		if c := Parse(line); c != nil {
			if !c.Expires.IsZero() {
				c.Expires = c.Expires.Add(ahead)
			}
			out = append(out, c)
		}
	}
	return out
}

// Pair is how c is written in the header Cookie and in document.cookie.
func Pair(c *http.Cookie) string { return pair(c.Name, c.Value) }

func pair(name, value string) string {
	if name == "" {
		return value
	}
	return name + "=" + value
}

func trim(s string) string { return strings.Trim(s, " \t") }

// storable reports whether a cookie may have this name and value.
func storable(name, value string) bool {
	if name == "" && value == "" || len(name)+len(value) > maxCookie || strings.ContainsAny(name, "=;") || strings.Contains(value, ";") {
		return false
	}
	for _, s := range [2]string{name, value} {
		for i := 0; i < len(s); i++ {
			if s[i] < ' ' || s[i] == 0x7f {
				return false
			}
		}
	}
	// One without a name must not look like it had one.
	return name != "" || !strings.Contains(value, "=") && prefixOf(value) == ""
}

// prefixes are those of names that promise something, the longer first.
var prefixes = [...]string{"__host-http-", "__host-", "__http-", "__secure-"}

func prefixOf(name string) string {
	low := strings.ToLower(name)
	for _, p := range prefixes {
		if strings.HasPrefix(low, p) {
			return p
		}
	}
	return ""
}

// seconds reads a Max-Age as http.Cookie has it: negative for no longer.
func seconds(v string) (int, bool) {
	digits := strings.TrimPrefix(v, "-")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	switch {
	case v[0] == '-' || err == nil && n == 0:
		return -1, true
	case err != nil || n > int(longest/time.Second):
		return int(longest / time.Second), true
	}
	return n, true
}

// Trusted reports whether what is sent to u can't be read on the way.
func Trusted(u *url.URL) bool {
	host := canonicalHost(u.Hostname())
	return strings.EqualFold(u.Scheme, "https") || host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "::1" || strings.HasPrefix(host, "127.")
}
