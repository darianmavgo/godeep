package gomiumgio

import (
	"testing"
)

// TestOutsideCrash has a client send tabs to addresses that show no page of their own: those
// that end the page there is, and those that nothing is at.
func TestOutsideCrash(t *testing.T) {
	a := attachTo(t, "about:blank")
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	for _, c := range []struct{ url, status string }{{"chrome://crash", "crashed"}, {"chrome://kill", "killed"}} {
		id, s := a.tab(`{"url":"about:blank"}`)
		a.value(s, "Inspector.enable", "")
		if r := a.ask(s, "Page.navigate", `{"url":"`+c.url+`"}`).Result; part(r, "errorText") != "net::ERR_ABORTED" || part(r, "loaderId") != "" {
			t.Errorf("%s: the answer is %s", c.url, r)
		}
		a.event(s, "Inspector.targetCrashed")
		if e := a.event("", "Target.targetCrashed").Params; part(e, "targetId") != id || part(e, "status") != c.status {
			t.Errorf("%s: the browser tells %s", c.url, e)
		}
		if why := part(a.ask(s, "Page.navigate", `{"url":"data:text/html,<title>again</title>"}`).Result, "errorText"); why != "" {
			t.Errorf("after %s: %s", c.url, why)
		}
		a.event(s, "Inspector.targetReloadedAfterCrash")
		a.becomes(s, "document.title", "again")
	}
	_, s := a.tab(`{"url":"about:blank"}`)
	for _, at := range []string{"chrome://nothing-such", "about:srcdoc"} {
		if why := part(a.ask(s, "Page.navigate", `{"url":"`+at+`"}`).Result, "errorText"); why != "net::ERR_INVALID_URL" {
			t.Errorf("%s: %q", at, why)
		}
	}
}
