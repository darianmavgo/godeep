package wire

import (
	_ "embed"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// The headers of requests that scripts made, as Chromium 162 sent them to a
// local server. A line starts with whether the server had asked for hints.
//
//go:embed testdata/order162.txt
var asSent string

func TestOrderOfScripts(t *testing.T) {
	s := of(t, nil)
	n := 0
	for line := range strings.Lines(asSent) {
		what, names, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			t.Fatal(line)
		}
		n++
		want := strings.Fields(names)
		var hs []field
		for _, name := range want {
			v := "x"
			switch name {
			case "sec-fetch-dest":
				v = "empty"
			case "accept":
				if v = "*/*"; strings.Contains(what, "accept") {
					v = "application/json"
				}
			case "cache-control", "pragma":
				v = "no-cache"
			}
			hs = append(hs, field{name, v})
		}
		for range 5 {
			rand.Shuffle(len(hs), func(i, j int) { hs[i], hs[j] = hs[j], hs[i] })
			var got []string
			for _, h := range s.order.arrange(slices.Clone(hs)) {
				got = append(got, h.name)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s\n got %v\nwant %v", what, got, want)
			}
		}
	}
	if n < 30 {
		t.Error("only", n)
	}
}

func FuzzBlinkOrder(f *testing.F) {
	f.Add("a bb ccc dddd eeeeeeee fffffffffffffffff " + strings.Repeat("g", 70))
	f.Fuzz(func(t *testing.T, s string) {
		in := strings.Fields(strings.ToLower(s))
		slices.Sort(in)
		in = slices.Compact(in)
		out := blinkOrder(in)
		slices.Sort(out)
		if !slices.Equal(in, out) {
			t.Errorf("%q became %q", in, out)
		}
	})
}
