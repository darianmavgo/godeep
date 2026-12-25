package wire

import (
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/mode"
)

// TestRowsOfOrder: each request.header_order.* of browser_settings is the order
// of its kind of request.
func TestRowsOfOrder(t *testing.T) {
	kinds := map[string][]field{
		"page":             {{"Upgrade-Insecure-Requests", "1"}},
		"page_redirected":  {{"Upgrade-Insecure-Requests", "1"}, {Redirected, "1"}},
		"page_ahead":       {{"Upgrade-Insecure-Requests", "1"}, {Ahead, "1"}},
		"page_ahead_cross": {{"Upgrade-Insecure-Requests", "1"}, {Ahead, "1"}, {"Sec-Fetch-Site", "cross-site"}},
		"in_page":          {{"Sec-Fetch-Dest", "image"}, {"Sec-Ch-Ua", "a"}},
		"in_page_hints":    {{"Sec-Fetch-Dest", "image"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"events_hints":     {{"Accept", "text/event-stream"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"cors":             {{"Origin", "a"}, {"Sec-Fetch-Dest", "font"}, {"Sec-Ch-Ua", "a"}},
		"cors_hints":       {{"Origin", "a"}, {"Sec-Fetch-Dest", "font"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"worker":           {{"Sec-Fetch-Dest", "worker"}},
		"preflight":        {{"Access-Control-Request-Method", "PUT"}},
	}
	for kind := range mode.Chromium().Under("request.header_order.") {
		have, ok := kinds[kind]
		if !ok {
			t.Errorf("no request of the kind %s", kind)
			continue
		}
		s, err := Of(mode.Chromium().With("request.header_order."+kind, "user-agent * cookie"))
		if err != nil {
			t.Fatal(err)
		}
		hs := append([]field{{"Cookie", "a"}}, append(have, field{"User-Agent", "a"})...)
		if hs = s.order.arrange(hs); len(hs) != len(have)+2-strings.Count(kind, "redirected")-strings.Count(kind, "ahead") || hs[0].name != "User-Agent" || hs[len(hs)-1].name != "Cookie" {
			t.Errorf("%s: %v", kind, hs)
		}
	}
}

// Headers that the table has no place for have one order, whatever net/http
// makes of them.
func TestOrderOfOthers(t *testing.T) {
	o := orders{"in_page": places("host * user-agent cookie")}
	want := []field{{"device-memory", "8"}, {"range", "bytes=0-"}, {"x-own", "1"}, {"x-own", "0"}, {"user-agent", "u"}, {"cookie", "b"}, {"cookie", "a"}}
	for _, hs := range [][]field{
		{want[4], want[2], want[1], want[3], want[0], want[5], want[6]},
		{want[5], want[6], want[0], want[2], want[3], want[4], want[1]},
	} {
		if hs = o.arrange(hs); !slices.Equal(hs, want) {
			t.Errorf("%v", hs)
		}
	}
}
