package content

import (
	"strings"
	"testing"
	"time"
)

// What a policy blocks is said in the console before the script goes on, and a
// beacon has one message only, as in Chromium 162.
func TestBlockedAtOnce(t *testing.T) {
	p := loadHTML(t, `<!doctype html><meta http-equiv="Content-Security-Policy" content="connect-src 'self'"><script>
		document.addEventListener("securitypolicyviolation", (e) => console.log("event " + e.blockedURI));
		navigator.sendBeacon("https://a.example/1", "x");
		console.log("one");
		fetch("https://a.example/2", { method: "POST", body: "y" }).catch((e) => console.log(e.message));
		console.log("two");</script>`)
	_ = p.Runtime.Settle(t.Context(), 100*time.Millisecond, 5*time.Second)
	var got []string
	for _, m := range p.Console {
		got = append(got, strings.Join(strings.Fields(m.Text)[:min(2, len(strings.Fields(m.Text)))], " "))
	}
	want := "Connecting to|one|Connecting to|Fetch API|two|"
	if s := strings.Join(got, "|"); !strings.HasPrefix(s, want) || strings.Count(s, "Fetch API") != 1 || strings.Count(s, "event https://a.example/") != 2 {
		t.Errorf("%s, not %s and the events", s, want)
	}
}
