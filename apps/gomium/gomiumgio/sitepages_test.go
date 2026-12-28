package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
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

	text("Recent activity", "No recently changed permissions")

	// The default of one kind.
	r.do(`camera.click()`)
	text("Default behavior", "No sites added", "Features that need a camera won't work")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Camera, "denied")
	state(a, content.Microphone, "prompt")
	r.do(`document.getElementById("default-open").click()`)
	if r.eval(`document.querySelectorAll(".add").length`) != "0" { // Chromium has none here either
		t.Error("sites can be added to the camera")
	}

	// Notifications default behavior.
	tab.navigate(sitesURL+"/notifications", true)
	r.run()
	text("Notifications", "Sites can ask to send notifications")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Notifications, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.Notifications, "prompt")

	// Images default behavior.
	tab.navigate(sitesURL+"/images", true)
	r.run()
	text("Images", "Sites can show images")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Images, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.Images, "granted")

	// Insecure content (mixed-script) default behavior.
	tab.navigate(sitesURL+"/insecureContent", true)
	r.run()
	text("Insecure content", "Sites can load insecure content")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.MixedScript, "granted")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.MixedScript, "denied")

	// Autoplay default behavior.
	tab.navigate(sitesURL+"/autoplay", true)
	r.run()
	text("Autoplay", "Sites can autoplay media")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Autoplay, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.Autoplay, "granted")

	// Cookies default behavior.
	tab.navigate(sitesURL+"/cookies", true)
	r.run()
	text("Cookies", "Sites can save and read cookie data")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.Cookies, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.Cookies, "granted")

	// Automatic fullscreen default behavior.
	tab.navigate(sitesURL+"/automaticFullscreen", true)
	r.run()
	text("Automatic fullscreen", "Sites can enter fullscreen automatically")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.AutomaticFullscreen, "granted")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.AutomaticFullscreen, "denied")

	// Automatic picture-in-picture default behavior.
	tab.navigate(sitesURL+"/autoPictureInPicture", true)
	r.run()
	text("Automatic picture-in-picture", "Sites can ask to automatically enter picture-in-picture")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.AutoPictureInPicture, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.AutoPictureInPicture, "prompt")

	// Persistent storage (durable-storage) default behavior.
	tab.navigate(sitesURL+"/durableStorage", true)
	r.run()
	text("Persistent storage", "Sites can ask for persistent storage")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.DurableStorage, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.DurableStorage, "prompt")

	// Embedded content (storage-access) default behavior.
	tab.navigate(sitesURL+"/storageAccess", true)
	r.run()
	text("Embedded content", "Sites can ask to access their data in embedded content")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.StorageAccess, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.StorageAccess, "prompt")

	// Window management (window-placement) default behavior.
	tab.navigate(sitesURL+"/windowPlacement", true)
	r.run()
	text("Window management", "Sites can ask to manage windows on your displays")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.WindowPlacement, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.WindowPlacement, "prompt")

	// Speaker selection default behavior.
	tab.navigate(sitesURL+"/speakerSelection", true)
	r.run()
	text("Speaker selection", "Sites can ask to select audio output devices")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.SpeakerSelection, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.SpeakerSelection, "prompt")

	// Fonts (local-fonts) default behavior.
	tab.navigate(sitesURL+"/localFonts", true)
	r.run()
	text("Fonts", "Sites can ask to use fonts installed on your device")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.LocalFonts, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.LocalFonts, "prompt")

	// Your device use (idle-detection) default behavior.
	tab.navigate(sitesURL+"/idleDetection", true)
	r.run()
	text("Your device use", "Sites can ask to know when you're actively using your device")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.IdleDetection, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.IdleDetection, "prompt")

	// Keyboard lock default behavior.
	tab.navigate(sitesURL+"/keyboardLock", true)
	r.run()
	text("Keyboard lock", "Sites can lock your keyboard")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.KeyboardLock, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.KeyboardLock, "granted")

	// Pointer lock default behavior.
	tab.navigate(sitesURL+"/pointerLock", true)
	r.run()
	text("Pointer lock", "Sites can lock your mouse pointer")
	r.do(`document.getElementById("default-block").click()`)
	state(a, content.PointerLock, "denied")
	r.do(`document.getElementById("default-open").click()`)
	state(a, content.PointerLock, "granted")

	// Sites with their own answer.
	tab.navigate(sitesURL+"/clipboard", true)
	r.run()
	r.do(`document.querySelector(".add").click()`)
	if got := r.eval(`document.activeElement.id + document.querySelector(".ask.open .do").disabled`); got != "add-blocktrue" {
		t.Errorf("Add opens %s", got)
	}
	r.do(`document.getElementById("add-allow").value = "a.test/some/page"; document.getElementById("add-allow").form.requestSubmit()`)
	r.do(`document.getElementById("add-block").value = "http://b.test:8080"; document.getElementById("add-block").form.requestSubmit()`)
	r.do(`document.getElementById("add-allow").value = "no site"; document.getElementById("add-allow").form.requestSubmit()`)
	state(a, content.ClipboardRead, "granted")
	state(b, content.ClipboardRead, "denied")
	if got := r.eval(`[...document.querySelectorAll(".site")].map((e) => e.text).join(" ")`); got != "http://b.test:8080 a.test" {
		t.Errorf("the sites are %s", got)
	}
	r.do(`document.querySelector(".site").closest(".row").querySelector(".button").click()`) // Remove
	state(b, content.ClipboardRead, "prompt")

	// The page of a site.
	r.do(`document.querySelector(".site").click()`)
	text("a.test", "Reset permissions")
	const chosen = `[...document.querySelectorAll("select")].map((e) => e.id + ":" + e.selectedOptions[0].text).join(" ")`
	if got := r.eval(chosen); !strings.HasPrefix(got, "camera:Ask (default) ") || !strings.Contains(got, " clipboard:Allow ") || !strings.Contains(got, " sound:Allow (default)") || !strings.Contains(got, " insecureContent:Block (default)") {
		t.Errorf("a.test has %s", got)
	}
	r.do(`sound.value = [...sound.options].find((o) => o.text === "Block").value; sound.dispatchEvent(new Event("change"))`)
	state(a, siteSound, "denied")

	// All sites, and a window after this one.
	tab.navigate(allSitesURL, true)
	r.run()
	text("All sites", "a.test")
	tab.navigate(sitesURL, true)
	r.run()
	text("a.test", "Allowed clipboard. Blocked sound.")
	r.win.awaitHistory(t.Context())
	r.win.Closed()
	r = openWith(t, st, string(siteTo(a)))
	defer r.win.Closed()
	tab = r.win.tab()
	if got := r.eval(chosen); !strings.Contains(got, " clipboard:Allow ") || !strings.Contains(got, " sound:Block") {
		t.Errorf("in the next window a.test has %s", got)
	}
	tab.setSite(a, "", "reset")
	state(a, content.ClipboardRead, "prompt")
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

// Scripts and pop-ups go by what the person has said of the site in the address
// bar, for its frames too.
func TestSitesScriptsAndPopups(t *testing.T) {
	s := newWebSite(t)
	s.page("bank.test/", `<!doctype html><title>Other</title>`)
	s.page("app.test/", `<!doctype html><title>quiet</title><meta http-equiv=Content-Security-Policy content="sandbox allow-scripts"><p onclick="document.title = 'clicked'">text</p><noscript>no scripts</noscript><script>document.title = "ran " + !!open("https://bank.test/");</script>`)
	s.page("frame.test/", `<!doctype html><title>framed</title><script>parent.postMessage("ran", "*")</script>`)
	s.page("top.test/", `<!doctype html><title>top</title><body><script>onmessage = (e) => { document.title = e.data; };</script><iframe src="https://frame.test/"></iframe>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("ran false")
	const app = "https://app.test"
	// By the icon the person allows it from then on.
	b.win.tab().reload()
	b.title("ran false")
	if !b.wait(5*time.Second, func() bool { return !b.win.tab().blocked.at[1].Empty() }) {
		t.Fatal("no icon")
	}
	press := func(r image.Rectangle) {
		b.r.click(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2)+float32(stripH))
		b.frame()
		b.frame()
	}
	signs := &b.win.tab().blocked
	press(signs.at[1])
	press(signs.buttons["always"])
	press(signs.buttons["Done"])
	if got := b.win.state(t.Context(), app, content.Popups); got != "granted" {
		t.Fatalf("pop-ups are %s", got)
	}
	b.win.tab().reload()
	b.tabs(2)
	b.win.closeTab(1)
	b.title("ran true")
	b.win.tell(app, []string{content.JavaScript}, "block")
	b.win.tab().reload()
	b.title("quiet")
	b.never("a script runs", func() bool { return b.win.tab().title() != "quiet" })
	if !b.win.tab().blocked.scripts || b.win.tab().blocked.at[0].Empty() {
		t.Error("no icon for the scripts")
	}
	if !b.win.tab().web.has() || !strings.Contains(b.win.tab().web.page.Doc.TextContent(), "no scripts") {
		t.Error("noscript isn't shown")
	}
	b.win.tell("https://frame.test", []string{content.JavaScript}, "block")
	b.win.tab().navigate("https://top.test/", true)
	b.title("ran") // it isn't the site in the address bar
}

// "Delete data" of a site leaves the others alone.
func TestSiteDataDeleted(t *testing.T) {
	s := newWebSite(t)
	const page = `<!doctype html><title></title><script>if (!localStorage.a) { localStorage.a = 1; document.cookie = "c=1"; document.title = "new " + location.host; } else document.title = location.host + " knows " + document.cookie;</script>`
	s.page("one.test/", page)
	s.page("two.test/", page)
	b := s.open(t, s.profile(), "https://one.test/")
	b.title("new one.test")
	go_ := func(at, title string) {
		t.Helper()
		b.win.tab().navigate(at, true)
		b.title(title)
	}
	go_("https://two.test/", "new two.test")
	b.win.awaitHistory(t.Context())
	of := string(siteTo("https://one.test"))
	go_(of, "Settings - one.test")
	main := func() string { return b.win.tab().web.page.Doc.TextContent() }
	if got := main(); !strings.Contains(got, "Stored data · 1 cookie") {
		t.Errorf("the page of the site has %q", got)
	}
	b.win.tab().clearSite("https://one.test")
	if !b.wait(10*time.Second, func() bool {
		w := b.win.tab()
		return !w.clearing && !w.loading && w.web.page != nil && strings.Contains(main(), "No usage data")
	}) {
		t.Fatal("it still has data")
	}
	go_("https://two.test/", "two.test knows c=1")
	go_("https://one.test/", "new one.test")
}
