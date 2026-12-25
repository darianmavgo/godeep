package wire

import (
	"slices"
	"strings"

	"github.com/quic-go/qpack"
)

// Arrange3 is Arrange of godeep/pkg/web/http3: the headers of a request over
// HTTP/3 in Chromium's order, which is that of HTTP/2. Each cookie is a header
// of its own there too (ValueSplittingHeaderList).
func (s Settings) Arrange3(in []qpack.HeaderField) []qpack.HeaderField {
	n := 0
	for n < len(in) && strings.HasPrefix(in[n].Name, ":") {
		n++
	}
	out := slices.Clone(in[:n])
	slices.SortStableFunc(out, func(a, b qpack.HeaderField) int { return s.pseudo[a.Name] - s.pseudo[b.Name] })
	var fs []field
	for _, f := range in[n:] {
		if f.Name != "cookie" {
			fs = append(fs, field{f.Name, f.Value})
			continue
		}
		for _, c := range strings.Split(f.Value, ";") {
			fs = append(fs, field{f.Name, strings.TrimPrefix(c, " ")})
		}
	}
	for _, f := range s.order.arrange(fs) {
		out = append(out, qpack.HeaderField{Name: f.name, Value: f.value})
	}
	return out
}
