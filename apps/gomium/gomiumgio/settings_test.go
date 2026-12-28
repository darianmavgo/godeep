package gomiumgio

import (
	"context"
	"errors"
	"image"
	"net"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

// settingsRig is a window on chrome://settings with a store.
type settingsRig struct {
	*rig
	t   *testing.T
	win *Window
}

func openWith(t *testing.T, st *settings.Store, target string, more ...func(*Options)) *settingsRig {
	t.Helper()
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	m, err := gomium.ModeHere(t.Context(), st, "")
	if err != nil {
		t.Fatal(err)
	}
	opt.Fetcher = &fetch.Fetcher{Dial: hereOnly}
	opt.Fetcher.SetMode(m)
	for _, fn := range more {
		fn(&opt)
	}
	r := &settingsRig{newRig(image.Pt(1264, 892)), t, New(theme(), opt, target)}
	settle(t, r.win)
	r.run()
	return r
}

// hereOnly connects to this computer and to no other.
func hereOnly(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if ip := net.ParseIP(host); err == nil && (host == "localhost" || ip != nil && ip.IsLoopback()) {
		return new(net.Dialer).DialContext(ctx, network, address)
	}
	return nil, errors.New("tests stay on this computer: " + address)
}

func (r *settingsRig) run() {
	for range 4 {
		r.frame(16*time.Millisecond, r.win.Frame)
	}
	settle(r.t, r.win)
	r.frame(16*time.Millisecond, r.win.Frame)
}

func (r *settingsRig) eval(js string) string {
	r.t.Helper()
	got, err := r.win.tab().web.page.EvalConsole(js)
	if err != nil {
		r.t.Fatal(js, err)
	}
	return strings.Trim(got, `"`)
}

func (r *settingsRig) do(js string) { r.t.Helper(); r.eval(js); r.run() }

func (r *settingsRig) value(key string) string { return r.win.ensureFetcher().Mode().Get(key) }

const switches = `[...document.querySelectorAll("[role=switch], [role=radio]")].map((e) => (e.ariaChecked === "true" ? "*" : "") + e.id).join(" ")`

// Every control of chrome://settings does what it says at once, is a row of
// browser_settings, and is so in the next window too.
func TestSettingsPage(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, SettingsURL)
	if got := r.eval("document.title"); got != "Settings" {
		t.Errorf("the title is %q", got)
	}
	win := r.win
	if got := r.eval(switches); got != "home *forward *ntp-shortcuts mru" {
		t.Fatalf("at first: %s", got)
	}
	before := win.tab().omni.rect.Min.X
	r.do(`home.click()`)
	if got := r.eval(switches); got != "*home *home-newtab home-own *forward *ntp-shortcuts mru" {
		t.Errorf("with the home button: %s", got)
	}
	if got := win.tab().omni.rect.Min.X; got != before+36 {
		t.Errorf("the address field is at %d, was at %d", got, before)
	}
	if got := win.home(); got != HomeURL {
		t.Error(got)
	}
	r.do(`document.getElementById("home-own").click()`)
	r.do(`document.getElementById("home-address").value = "chrome://bookmarks"; document.querySelector("button").click()`)
	if got := win.home(); got != BookmarksURL {
		t.Errorf("home is %s", got)
	}
	r.do(`document.getElementById("home-address").value = "no page"; document.querySelector("button").click()`)
	if got := win.home(); got != BookmarksURL {
		t.Errorf("an address that is none makes home %s", got)
	}
	r.do(`forward.click()`)
	if got := r.value(showForward); got != "false" {
		t.Errorf("forward=%q, want false", got)
	}
	r.do(`forward.click()`)
	r.do(`document.getElementById("ntp-shortcuts").click()`)
	if got := r.value(ntpShortcuts); got != "false" {
		t.Errorf("ntpShortcuts=%q, want false", got)
	}
	win.tab().navigate(HomeURL, true)
	r.run()
	if got := r.eval(`document.querySelectorAll("#tiles .cell").length`); got != "0" {
		t.Errorf("newtab tiles when shortcuts hidden = %s, want 0", got)
	}
	win.tab().navigate(appearanceURL, true)
	r.run()
	r.do(`document.getElementById("ntp-shortcuts").click()`)

	// Text sizes, on this page and in the next.
	r.do(`size.value = [...size.options].find((o) => o.text === "Very large").value; size.dispatchEvent(new Event("change"))`)
	if a, b := r.value(textSize), r.value(fixedSize); a != "24" || b != "21" {
		t.Errorf("the sizes are %s and %s", a, b)
	}
	r.do(`document.querySelector("main").innerHTML = "<p id=a style='font-size:medium'>a<p id=b style='font-size:1rem'>b<p id=c style='font-size:initial;font-family:monospace'>c"`)
	if got := r.eval(`[a, b, c].map((e) => getComputedStyle(e).fontSize).join(" ")`); got != "24px 24px 21px" {
		t.Errorf("text is %s", got)
	}
	win.tab().setSetting(textSize, "16")
	r.run()
	if got := r.eval(`[a, b, c].map((e) => getComputedStyle(e).fontSize).join(" ")`); got != "16px 16px 13px" {
		t.Errorf("text is %s again", got)
	}
	win.tab().setSetting(minTextSize, "14")
	r.run()
	if got := r.eval(`[a, b, c].map((e) => getComputedStyle(e).fontSize).join(" ")`); got != "16px 16px 14px" {
		t.Errorf("with min-size 14 text is %s", got)
	}
	win.tab().setSetting(minTextSize, "0")
	r.run()

	// HTTPS-Only and Protected content (EME) toggles on chrome://settings/privacy.
	win.tab().navigate(privacyURL, true)
	r.run()
	r.do(`document.getElementById("https-only").click()`)
	if got := r.value(httpsOnly); got != "true" {
		t.Errorf("httpsOnly=%q, want true", got)
	}
	r.do(`document.getElementById("https-only").click()`)
	r.do(`eme.click()`)
	if got := r.value(encryptedMedia); got != "false" {
		t.Errorf("eme=%q, want false", got)
	}
	r.do(`eme.click()`)

	// Do Not Track and Global Privacy Control toggles on chrome://settings/cookies.
	win.tab().navigate(cookiesURL, true)
	r.run()
	r.do(`dnt.click()`)
	r.do(`gpc.click()`)
	if r.value(doNotTrack) != "true" || r.value(universalOptOut) != "true" {
		t.Errorf("dnt=%q gpc=%q, want true/true", r.value(doNotTrack), r.value(universalOptOut))
	}
	r.do(`dnt.click()`)
	r.do(`gpc.click()`)
	if r.value(doNotTrack) != "false" || r.value(universalOptOut) != "false" {
		t.Errorf("dnt=%q gpc=%q after reset, want false/false", r.value(doNotTrack), r.value(universalOptOut))
	}

	// Ctrl+Tab goes back and forth between two tabs.
	win.tab().navigate(SettingsURL, true)
	r.run()
	win.OpenTab(BookmarksURL, false)
	win.OpenTab(HistoryURL, false)
	next := func() int {
		r.router.Queue(key.Event{Name: key.NameTab, Modifiers: key.ModCtrl, State: key.Press})
		r.run()
		return win.cur
	}
	if a, b := next(), next(); a != 1 || b != 2 {
		t.Errorf("Ctrl+Tab goes to %d and %d", a, b)
	}
	win.setCur(0)
	r.run()
	r.do(`mru.click()`)
	if a, b := next(), next(); a != 2 || b != 0 {
		t.Errorf("between the last two it goes to %d and %d", a, b)
	}

	// The home button and its keys.
	homeAt := float32(win.tab().omni.rect.Min.X - 121 + 95)
	r.click(homeAt, 63)
	r.run()
	if got := win.tab().currentURL(); got != BookmarksURL {
		t.Errorf("the home button leads to %s", got)
	}
	win.tab().navigate(HistoryURL, true)
	r.run()
	home := chordOf(cmdHome)
	r.router.Queue(key.Event{Name: home.name, Modifiers: home.mods, State: key.Press})
	r.run()
	if got := win.tab().currentURL(); got != BookmarksURL {
		t.Errorf("the keys lead to %s", got)
	}

	// Another page changes nothing.
	win.tab().navigate(setURL+"?key="+showHome+"&value=false", true)
	r.run()
	if r.value(showHome) != "true" {
		t.Error("a page that isn't the settings has changed one")
	}
	if err := gomium.Choose(t.Context(), st, "chromium162", "browser_identity.version", "1"); err == nil {
		t.Error("the settings change what isn't among them")
	}
	win.Closed()

	if err := gomium.Choose(t.Context(), st, win.ensureFetcher().Mode().Name, showForward, "false"); err != nil {
		t.Fatal(err)
	}
	r = openWith(t, st, SettingsURL)
	defer r.win.Closed()
	if got := r.eval(switches); got != "*home home-newtab *home-own forward *ntp-shortcuts *mru" {
		t.Errorf("in the next window: %s", got)
	}
	if got := r.win.tab().omni.rect.Min.X; got != before {
		t.Errorf("with home and without forward the address field is at %d, not %d", got, before)
	}
}

// What the browser opens at its start.
func TestStartup(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	tabs := func(r *settingsRig) string { return strings.Join(r.win.addresses(), " ") }
	r := openWith(t, st, startupURL)
	if got := r.eval(switches); got != "*new last pages" {
		t.Fatalf("at first: %s", got)
	}
	r.do(`pages.click()`)
	for _, u := range []string{BookmarksURL, HistoryURL, "chrome://settings"} {
		r.do(`add.value = "` + u + `"; document.querySelector("button").click()`)
	}
	r.do(`document.querySelectorAll("a.button")[2].click()`) // Remove
	if got := r.value(startupPages); got != BookmarksURL+" "+HistoryURL {
		t.Errorf("the pages are %q", got)
	}
	r.win.Closed()

	r = openWith(t, st, HomeURL)
	if got := tabs(r); got != BookmarksURL+" "+HistoryURL || r.win.cur != 0 {
		t.Errorf("it starts with %s, tab %d", got, r.win.cur)
	}
	r.win.OpenTab(startupURL, true)
	r.run()
	r.do(`current.click()`)
	r.do(`last.click()`)
	if got := r.value(startupPages); got != BookmarksURL+" "+HistoryURL {
		t.Errorf("the current pages are %q", got)
	}
	r.win.setCur(1)
	r.run()
	if _, ok, _ := tabsTable(st).Get(t.Context(), "session"); ok {
		t.Error("the tabs are stored at once")
	}
	r.frame(3*time.Second, r.win.Frame)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if k, _, _ := tabsTable(st).Get(t.Context(), "session"); len(k.Tabs) == 3 && k.Cur == 1 {
			break
		} else if time.Now().After(end) {
			t.Fatalf("stored: %+v", k)
		}
	}
	r.win.closeTab(0)
	r.win.Closed()

	r = openWith(t, st, HomeURL)
	if got := tabs(r); got != HistoryURL+" "+startupURL || r.win.cur != 0 {
		t.Errorf("it goes on with %s, tab %d", got, r.win.cur)
	}
	r.win.Closed()
	r = openWith(t, st, BookmarksURL) // what was asked for is all
	if got := tabs(r); got != BookmarksURL {
		t.Errorf("asked for the bookmarks: %s", got)
	}
	r.win.Closed()
}

// TestHTTPSOnlyMode verifies preference.https_only_mode_enabled upgrades
// top-level http:// navigations to https:// in the GUI window (loadTarget).
func TestHTTPSOnlyMode(t *testing.T) {
	s := newWebSite(t)
	s.page("secure.test/", `<!doctype html><title>scheme</title><script>document.title = location.protocol;</script>`)
	b := s.open(t, s.profile(), "http://secure.test/")
	b.title("http:")

	b.win.ensureFetcher().Prefer(httpsOnly, "true")
	b.win.tab().navigate("http://secure.test/", true)
	b.title("https:")
}
