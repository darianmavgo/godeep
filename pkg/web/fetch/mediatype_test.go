package fetch

import (
	"net/http"
	"testing"
)

func TestContentType(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"text/html;charset=gbk"}, "text/html;charset=gbk"},
		{[]string{"application/json", "text/html; charset=utf-8"}, "text/html; charset=utf-8"},
		{[]string{"text/plain, text/html"}, "text/html"},
		{[]string{"text/html;charset=gbk, text/html"}, "text/html;charset=gbk"},
		{[]string{"text/html;charset=gbk", "text/plain", "text/html"}, "text/html"},
		{[]string{"text/html", "nonsense"}, "text/html"},
		{[]string{"text/html", "*/*"}, "text/html"},
		{[]string{`text/html;x=",text/plain"`}, `text/html;x=",text/plain"`},
	} {
		if got := ContentType(http.Header{"Content-Type": c.in}); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
}
