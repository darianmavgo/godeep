package http3

import (
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/quic-go/qpack"
)

// What Arrange makes of the headers is what is sent.
func TestArrange(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://site.test/a?b", nil)
	r.Header.Set("User-Agent", "x")
	r.Header.Set("Cookie", "a=1; b=2")
	w := newRequestWriter()
	w.arrange = func(in []qpack.HeaderField) []qpack.HeaderField {
		slices.SortFunc(in, func(a, b qpack.HeaderField) int {
			if a.Name < b.Name {
				return 1
			}
			return -1
		})
		return append(in, qpack.HeaderField{Name: "last", Value: "1"})
	}
	if _, err := w.encodeHeaders(r, false, "", 0, false); err != nil {
		t.Fatal(err)
	}
	var got []string
	next := qpack.NewDecoder().Decode(w.headerBuf.Bytes())
	for {
		f, err := next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, f.Name+"="+f.Value)
	}
	if want := []string{"user-agent=x", "cookie=a=1; b=2", ":scheme=https", ":path=/a?b", ":method=GET", ":authority=site.test", "last=1"}; !slices.Equal(got, want) {
		t.Errorf("sent %q", got)
	}
}
