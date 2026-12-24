package content

import (
	"context"
	"testing"
)

// Only a page that came safely, and a frame that it lets, gets a device.
func TestAsksForDevices(t *testing.T) {
	asked := 0
	person := Permissions{Ask: func(context.Context, string, ...string) bool { asked++; return true },
		Answer: func(string, string) string { return "granted" }}
	not := func(kind string) func(string) bool { return func(k string) bool { return k != kind } }
	for _, c := range []struct {
		a    *asks
		kind string
		want bool
	}{
		{&asks{Permissions: person, site: "https://plant.test", may: nil, safe: true}, Camera, true},
		{&asks{Permissions: person, site: "http://plant.test", may: nil, safe: false}, Camera, false},
		{&asks{Permissions: person, site: "http://plant.test", may: nil, safe: false}, Microphone, false},
		{&asks{Permissions: person, site: "http://plant.test", may: nil, safe: false}, LocalNetwork, true},
		{&asks{Permissions: person, site: "https://plant.test", may: not(Camera), safe: true}, Camera, false},
		{&asks{Permissions: person, site: "https://plant.test", may: not(Camera), safe: true}, Microphone, true},
		{&asks{Permissions: person, site: "", may: nil, safe: true}, Camera, false},
		{nil, Camera, false},
	} {
		asked = 0
		if got := c.a.ask(t.Context(), c.kind); got != c.want || (asked == 1) != c.want {
			t.Errorf("%+v %s: %v, asked %d times", c.a, c.kind, got, asked)
		}
		if got := c.a.answer(c.kind); c.want != (got == "granted") {
			t.Errorf("%+v %s: %s", c.a, c.kind, got)
		}
	}
}
