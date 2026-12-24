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
		{&asks{person, "https://plant.test", nil, true}, Camera, true},
		{&asks{person, "http://plant.test", nil, false}, Camera, false},
		{&asks{person, "http://plant.test", nil, false}, Microphone, false},
		{&asks{person, "http://plant.test", nil, false}, LocalNetwork, true},
		{&asks{person, "https://plant.test", not(Camera), true}, Camera, false},
		{&asks{person, "https://plant.test", not(Camera), true}, Microphone, true},
		{&asks{person, "", nil, true}, Camera, false},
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
