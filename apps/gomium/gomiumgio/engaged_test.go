package gomiumgio

import (
	"testing"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/engagement"
)

// Which pages may play sound before a click: those of a site where people play
// media, and those that the user came to by a click in one of the same site.
func TestSoundFromTheStart(t *testing.T) {
	s := newWebSite(t)
	const page = wide + `<script>document.title = location.host + " " + new AudioContext().state</script>
		<a id=near href="https://www.app.test/">near</a><a id=far href="https://other.test/">far</a>
		<a id=tab target=_blank href="https://app.test/2">tab</a>`
	for _, at := range []string{"app.test/", "app.test/2", "www.app.test/", "other.test/", "www.youtube.com/"} {
		s.page(at, page)
	}
	profile := s.profile()
	b := s.open(t, profile, "https://www.youtube.com/")
	b.title("www.youtube.com running")
	b.win.tab().navigate("https://app.test/", true)
	b.title("app.test suspended")
	b.click("near")
	b.title("www.app.test running")
	b.click("far")
	b.title("other.test suspended")
	b.win.tab().navigate("https://app.test/", true)
	b.title("app.test suspended")
	b.click("tab")
	b.tabs(2)
	b.title("app.test running")
	b.win.tab().reload() // the user's, not the page's
	b.title("app.test suspended")

	// A visit counts when the last tab of it ends.
	b.win.closeTab(1)
	b.win.closeTab(0)
	b.win.awaitHistory(t.Context())
	got, err := settings.ForPackage[engagement.Score](b.win.opt.Store, engagement.Package).Map(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for at, visits := range map[string]int{"https://www.youtube.com": 1, "https://app.test": 2, "https://www.app.test": 1, "https://other.test": 1} {
		if got[at].Visits != visits || got[at].Heard != 0 {
			t.Errorf("%s: %+v, want %d visits", at, got[at], visits)
		}
	}
}
