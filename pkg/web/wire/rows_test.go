package wire

import (
	"testing"

	"godeep/pkg/web/mode"
)

// TestRowsOfOrder: each request.header_order.* of browser_settings is the order
// of its kind of request.
func TestRowsOfOrder(t *testing.T) {
	kinds := map[string][]field{
		"page":          {{"Upgrade-Insecure-Requests", "1"}},
		"in_page":       {{"Sec-Fetch-Dest", "image"}, {"Sec-Ch-Ua", "a"}},
		"in_page_hints": {{"Sec-Fetch-Dest", "image"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"events_hints":  {{"Accept", "text/event-stream"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"cors":          {{"Origin", "a"}, {"Sec-Fetch-Dest", "font"}, {"Sec-Ch-Ua", "a"}},
		"cors_hints":    {{"Origin", "a"}, {"Sec-Fetch-Dest", "font"}, {"Sec-Ch-Ua", "a"}, {"Sec-Ch-Ua-Full-Version-List", "a"}},
		"worker":        {{"Sec-Fetch-Dest", "worker"}},
		"preflight":     {{"Access-Control-Request-Method", "PUT"}},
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
		if s.order.arrange(hs); hs[0].name != "User-Agent" || hs[len(hs)-1].name != "Cookie" {
			t.Errorf("%s: %v", kind, hs)
		}
	}
}
