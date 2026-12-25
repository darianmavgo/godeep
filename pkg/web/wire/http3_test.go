package wire

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/quic-go/qpack"
)

// The order in which Chromium 162 asked for a page's icon over HTTP/3.
func TestArrange3(t *testing.T) {
	want := []qpack.HeaderField{
		{Name: ":method", Value: "GET"}, {Name: ":authority", Value: "site.test"}, {Name: ":scheme", Value: "https"}, {Name: ":path", Value: "/favicon.ico"},
		{Name: "sec-ch-ua-platform", Value: `"Windows"`}, {Name: "user-agent", Value: "x"}, {Name: "sec-ch-ua", Value: "y"}, {Name: "sec-ch-ua-mobile", Value: "?0"},
		{Name: "accept", Value: "image/*"}, {Name: "sec-fetch-site", Value: "same-origin"}, {Name: "sec-fetch-mode", Value: "no-cors"}, {Name: "sec-fetch-dest", Value: "image"},
		{Name: "referer", Value: "https://site.test/"}, {Name: "accept-encoding", Value: "gzip, deflate, br, zstd"}, {Name: "accept-language", Value: "en-US,en;q=0.9"},
		{Name: "cookie", Value: "a=1"}, {Name: "cookie", Value: "b=2"}, {Name: "priority", Value: "u=1, i"},
	}
	s := of(t, nil)
	for range 50 {
		in := slices.Clone(want[:15])
		in = append(in, qpack.HeaderField{Name: "cookie", Value: "a=1; b=2"}, want[17], qpack.HeaderField{Name: "gomium-redirected", Value: "1"})
		rand.Shuffle(4, func(i, j int) { in[i], in[j] = in[j], in[i] })
		rand.Shuffle(len(in)-4, func(i, j int) { in[4+i], in[4+j] = in[4+j], in[4+i] })
		if got := s.Arrange3(in); !slices.Equal(got, want) {
			t.Fatalf("got %q", got)
		}
	}
}
