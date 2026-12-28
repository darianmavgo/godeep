package gomiumgio

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/fetch"
)

// browserRig is a browser whose windows open others.
type browserRig struct {
	t      *testing.T
	st     *settings.Store
	all    Profiles
	opened []*settingsRig
	closed []bool
}

func (b *browserRig) open(target string, incognito bool, made func(*Window)) {
	b.t.Helper()
	i := len(b.opened)
	b.closed = append(b.closed, false)
	opt := localOptions(new(bool))
	opt.Close = func() { b.closed[i] = true }
	opt.Store, opt.NewWindow = b.st, b.open
	m, err := gomium.ModeHere(b.t.Context(), b.st, "")
	if err != nil {
		b.t.Fatal(err)
	}
	first := func() *fetch.Fetcher {
		f := &fetch.Fetcher{Cookies: cookies.NewCookieJar()}
		f.SetMode(devtools.Flagged(b.t.Context(), b.st, m))
		return f
	}
	if opt.Profile = b.all.Use("", first); incognito {
		opt.Profile.Unused()
		opt.Profile = b.all.UseIncognito("", first)
	}
	r := &settingsRig{newRig(image.Pt(1264, 892)), b.t, New(theme(), opt, target)}
	if made != nil {
		made(r.win)
	}
	b.opened = append(b.opened, r)
	r.run()
}

// last is the window opened last, of n.
func (b *browserRig) last(n int) *settingsRig {
	b.t.Helper()
	if len(b.opened) != n {
		b.t.Fatalf("%d windows were opened, want %d", len(b.opened), n)
	}
	return b.opened[n-1]
}

// Nothing of what an incognito window does is there for others or later, and
// it has of the person's what it has in Chromium.
func TestIncognitoKeepsNothing(t *testing.T) {
	srv := manyPages(t)
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	ctx := context.Background()
	b.open(srv.URL+"/a", false, nil)
	normal := b.opened[0]
	const write = `document.cookie = "who=%; max-age=3600"; localStorage.who = "%"`
	const read = `document.cookie + "|" + localStorage.who`
	normal.do(strings.ReplaceAll(write, "%", "normal"))
	site := siteOf(srv.URL)
	normal.win.tell(site, []string{content.Popups}, "allow")
	normal.win.tell(site, []string{"clipboard-read"}, "allow")
	normal.win.tell(site, []string{"camera"}, "block")
	normal.win.awaitHistory(ctx)
	time.Sleep(100 * time.Millisecond) // for the answers in the store

	normal.press("N", key.ModShortcut|key.ModShift)
	r := b.last(2)
	win := r.win
	if !win.incognito() || win.Title() != "New Incognito Tab" || !strings.Contains(r.eval("document.body.innerText"), "You’ve gone Incognito") {
		t.Fatalf("a window with %q", win.Title())
	}
	win.tab().navigate(srv.URL+"/b", true)
	r.run()
	if got := r.eval(read); got != "|undefined" {
		t.Errorf("it starts with %s", got)
	}
	r.do(strings.ReplaceAll(write, "%", "secret"))
	for kind, want := range map[string]string{content.Popups: "granted", "clipboard-read": "prompt", "camera": "denied"} {
		if got := win.state(ctx, site, kind); got != want {
			t.Errorf("%s is %s, want %s", kind, got, want)
		}
	}
	win.tell(site, []string{"microphone"}, "allow")
	win.tab().ToggleBookmark()
	if normal.run(); !normal.win.IsBookmarked(srv.URL + "/b") {
		t.Error("the bookmark isn't in the normal window")
	}

	// Another incognito window has the same profile.
	r.press("N", key.ModShortcut|key.ModShift)
	other := b.last(3)
	other.win.tab().navigate(srv.URL+"/c", true)
	other.run()
	if got := other.eval(read); got != "who=secret|secret" || win.state(ctx, site, "microphone") != "granted" {
		t.Errorf("the second window has %s", got)
	}
	if got := normal.eval(read); got != "who=normal|normal" {
		t.Errorf("the normal window has %s", got)
	}
	other.win.Closed()
	win.awaitHistory(ctx)
	win.Closed()
	if n := len(normal.win.profile.recentlyClosed()) + len(win.profile.recentlyClosed()); n != 0 {
		t.Errorf("%d closed windows can be opened again", n)
	}

	// It is gone with the last of them.
	normal.press("N", key.ModShortcut|key.ModShift)
	again := b.last(4)
	again.win.tab().navigate(srv.URL+"/d", true)
	again.run()
	if got := again.eval(read); got != "|undefined" || again.win.state(ctx, site, "microphone") != "prompt" {
		t.Errorf("a later one has %s", got)
	}
	again.win.Closed()
	normal.win.Closed()

	hist, err := b.st.WebHistoryList(ctx, 50)
	if err != nil || len(hist) != 1 || hist[0].URL != srv.URL+"/a" {
		t.Errorf("the history is %v %v", hist, err)
	}
	if told, err := b.st.WebSiteSettings(ctx); err != nil || len(told) != 3 {
		t.Errorf("sites were told %v %v", told, err)
	}
	jar, err := cookies.OpenCookieJarStore(ctx, b.st)
	if err != nil || jar.Count() != 1 {
		t.Errorf("%d cookies are kept, %v", jar.Count(), err)
	}
}

// The button, the menu and the keys of an incognito window, and the pages that
// open in a normal one.
func TestIncognitoWindow(t *testing.T) {
	if onMac {
		t.Skip("the keys and names here are those of Windows")
	}
	srv := manyPages(t)
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	b.open(srv.URL+"/a", false, nil)
	b.opened[0].appMenu()
	b.opened[0].pick("New Incognito window")
	r := b.last(2)
	win := r.win
	if got := r.appMenu().labels(); !strings.HasPrefix(got, "New Incognito tab|New window|New Incognito window|Incognito|") || strings.Contains(got, "History") {
		t.Errorf("the menu has %s", got)
	}
	r.pick("New Incognito tab")
	if win.Tabs() != 2 || !isHomeURL(win.tab().currentURL()) {
		t.Errorf("the tabs are %v", win.addresses())
	}

	press := func(name string) {
		t.Helper()
		at, ok := win.account.at[name]
		if !ok {
			t.Fatalf("no %q in %v", name, win.account.at)
		}
		r.click(float32(at.Min.X+at.Dx()/2), float32(at.Min.Y+at.Dy()/2+int(stripH)))
		r.run()
	}
	r.press("H", key.ModCtrl)
	if win.account.about != aboutHistory || win.account.tab != win.tab() {
		t.Error("Ctrl+H says nothing")
	}
	press("Got it")
	if win.account.tab != nil || b.closed[1] {
		t.Error("the bubble is still there, or the window isn't")
	}
	win.tab().navigate("chrome://settings", true)
	r.run()
	b.opened[0].run()
	if n := b.last(2); b.opened[0].win.Tabs() != 2 || b.opened[0].win.tab().currentURL() != SettingsURL || !isHomeURL(n.win.tab().currentURL()) {
		t.Errorf("the settings aren't in the normal window: %v", b.opened[0].win.addresses())
	}
	win.tab().navigate(BookmarksURL, true)
	r.run()
	if win.tab().currentURL() != BookmarksURL {
		t.Error("the bookmarks aren't in the window")
	}

	r.press("N", key.ModCtrl)
	if b.last(3).win.incognito() {
		t.Error("Ctrl+N opened an incognito window")
	}
	win.openWindowFrom(content.Referral{}, srv.URL+"/c")
	if two := b.last(4); !two.win.incognito() || win.closeIncognitoLabel() != "Close Incognito (2 windows)" {
		t.Error("a window of an incognito page is a normal one")
	}
	r.press(key.NameDeleteForward, key.ModCtrl|key.ModShift)
	press("Close windows")
	for _, i := range []int{1, 3} {
		b.opened[i].run()
	}
	if got := b.closed; !got[1] || !got[3] || got[0] || got[2] {
		t.Errorf("closed are %v", got)
	}
	for _, r := range b.opened {
		r.win.Closed()
	}
}

// chrome://settings/cookies blocks the cookies of other sites everywhere, or in
// incognito windows only, whose new tab page says so.
func TestCookieSetting(t *testing.T) {
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	b.open(cookiesURL, false, nil)
	r := b.opened[0]
	blocks := func(r *settingsRig) bool { return r.win.ensureFetcher().Cookies.BlocksThirdParty() }
	if got := r.eval(switches); got != "*cookies-allow cookies-block dnt gpc" || blocks(r) {
		t.Fatalf("at first: %s", got)
	}
	b.open(HomeURL, true, nil)
	const says = `document.getElementById("cookie-controls").checkVisibility()`
	if private := b.last(2); !blocks(private) || private.eval(says) != "true" {
		t.Error("an incognito window lets them through")
	}
	r.do(`document.getElementById("cookies-block").click()`)
	if got := r.eval(switches); got != "cookies-allow *cookies-block dnt gpc" || !blocks(r) {
		t.Errorf("blocked: %s", got)
	}
	for _, r := range b.opened {
		r.win.Closed()
	}
}
