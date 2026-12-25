package gomiumgio

import (
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
)

// Site settings: the defaults, the sites with an answer of their own, and the
// page of a site.
func TestSitePages(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, sitesURL)
	tab := r.win.tab()
	state := func(site, kind, want string) {
		t.Helper()
		if got := r.win.state(t.Context(), site, kind); got != want {
			t.Errorf("%s of %s is %s, want %s", kind, site, got, want)
		}
	}
	text := func(want ...string) {
		t.Helper()
		got := r.eval(`document.querySelector("main").innerText`)
		for _, s := range want {
			if !strings.Contains(got, s) {
				t.Errorf("no %q in %q", s, got)
			}
		}
	}
	const a, b = "https://a.test", "http://b.test:8080"
	text("Site settings", "Permissions", "Sites can ask to use your camera", "Content", "Sites can play sound")

	// The default of one kind.
	r.do(`camera.click()`)
	text("Default behavior", "No sites added", "Features that need a camera won't work")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Camera, "denied")
	state(a, content.Microphone, "prompt")

	// Sites with their own answer.
	r.do(`document.getElementById("add-allow").value = "a.test/some/page"; document.getElementById("add-allow").form.requestSubmit()`)
	r.do(`document.getElementById("add-block").value = "http://b.test:8080"; document.getElementById("add-block").form.requestSubmit()`)
	r.do(`document.getElementById("add-allow").value = "no site"; document.getElementById("add-allow").form.requestSubmit()`)
	state(a, content.Camera, "granted")
	state(b, content.Camera, "denied")
	if got := r.eval(`[...document.querySelectorAll(".site")].map((e) => e.text).join(" ")`); got != "http://b.test:8080 a.test" {
		t.Errorf("the sites are %s", got)
	}
	r.do(`document.getElementById("default-open").click()`)
	r.do(`document.querySelector(".site").closest(".row").querySelector(".button").click()`) // Remove
	state(b, content.Camera, "prompt")

	// The page of a site.
	r.do(`document.querySelector(".site").click()`)
	text("a.test", "Reset permissions")
	const chosen = `[...document.querySelectorAll("select")].map((e) => e.id + ":" + e.selectedOptions[0].text).join(" ")`
	if got := r.eval(chosen); !strings.HasPrefix(got, "camera:Allow microphone:Ask (default)") || !strings.HasSuffix(got, "sound:Allow (default)") {
		t.Errorf("a.test has %s", got)
	}
	r.do(`sound.value = [...sound.options].find((o) => o.text === "Block").value; sound.dispatchEvent(new Event("change"))`)
	state(a, siteSound, "denied")

	// All sites, and a window after this one.
	tab.navigate(allSitesURL, true)
	r.run()
	text("All sites", "a.test")
	r.win.awaitHistory(t.Context())
	r.win.Closed()
	r = openWith(t, st, string(siteTo(a)))
	defer r.win.Closed()
	tab = r.win.tab()
	if got := r.eval(chosen); !strings.HasPrefix(got, "camera:Allow ") || !strings.HasSuffix(got, "sound:Block") {
		t.Errorf("in the next window a.test has %s", got)
	}
	tab.setSite(a, "", "reset")
	state(a, content.Camera, "prompt")
	state(a, siteSound, "granted")

	// No other page of the settings, and no page of the web, changes a site.
	for _, from := range []string{SettingsURL, HistoryURL} {
		tab.navigate(from, true)
		r.run()
		tab.navigate(string(siteAnswerTo(a, content.Camera, "allow")), true)
		r.run()
		state(a, content.Camera, "prompt")
	}
}
