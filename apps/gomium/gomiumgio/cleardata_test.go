package gomiumgio

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/cookies"
)

// The dialog deletes the kinds that are ticked, of the time chosen, and keeps
// both for the next time.
func TestClearData(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	win, ctx := r.win, t.Context()
	jar, err := cookies.OpenCookieJarStore(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	win.ensureFetcher().SetCookieJar(jar)
	at, _ := url.Parse(srv.URL)
	jar.SetCookies(at, []*http.Cookie{{Name: "c", Value: "1", MaxAge: 3600}})
	r.do(`localStorage.k = sessionStorage.k = "v"; 1`)
	now := time.Now()
	for _, d := range []settings.WebDownload{{URL: srv.URL + "/file", Name: "new", Start: now}, {URL: srv.URL + "/file", Name: "old", Start: now.Add(-3 * time.Hour)}} {
		if err := st.WebDownloadPut(ctx, d, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.WebSiteSettingPut(ctx, settings.WebSiteSetting{Site: srv.URL, Kind: "camera", Answer: "allow", Changed: now}); err != nil {
		t.Fatal(err)
	}
	win.openTab(srv.URL+"/b", true)
	r.run()
	win.closeTab(win.cur)
	r.run()

	open := func() {
		t.Helper()
		r.press(chordOf(cmdClearData).name, chordOf(cmdClearData).mods)
		if got := builtInURL(win.tab().currentURL()); got != clearDataURL {
			t.Fatal("it opened", got)
		}
	}
	del := func() {
		t.Helper()
		r.do(`document.getElementById("delete").click(); 1`)
		for end := time.Now().Add(20 * time.Second); win.tab().clearing; r.run() {
			if time.Now().After(end) {
				t.Fatal("it doesn't end")
			}
			time.Sleep(10 * time.Millisecond)
		}
		r.run()
		if got := builtInURL(win.tab().currentURL()); got != privacyURL {
			t.Error("after it the page is", got)
		}
	}
	text := func(id string) string { return r.eval(`document.getElementById("` + id + `").parentElement.innerText`) }

	open()
	const chips = `[...document.querySelectorAll("#periods>button")].filter((b) => !b.hidden).map((b) => b.innerText + (b.ariaChecked === "true" ? "*" : "")).join()`
	if got := r.eval(chips); got != "Last 15 min,Last hour*,Last 24 hours,Last 7 days,More" {
		t.Error("the times are", got)
	}
	host := at.Hostname()
	for id, want := range map[string]string{"browsing_history": "From " + host, "cookies": "From 1 site", "cache": "Less than 1 MB", "download_history": "1 item"} {
		if got := text(id); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	if got := r.eval(`document.getElementById("site_settings").checked + " " + document.getElementById("site_settings").parentElement.hidden`); got != "false true" {
		t.Error("site settings:", got)
	}
	r.do(`document.getElementById("cookies").click(); 1`)
	del()
	hist, _ := st.WebHistoryList(ctx, 10)
	list, _ := st.WebDownloads(ctx, 10)
	told, _ := st.WebSiteSettings(ctx)
	if len(hist) != 0 || len(win.recentHistory()) != 0 || len(list) != 1 || list[0].Name != "old" || len(told) != 1 || jar.Count() != 1 {
		t.Errorf("left are %d and %d visits, %v, %d answers, %d cookies", len(hist), len(win.recentHistory()), list, len(told), jar.Count())
	}
	if _, ok := win.profile.lastClosed(false); ok {
		t.Error("the closed tab can be opened again")
	}

	open()
	if got := r.eval(`document.getElementById("cookies").checked`); got != "false" {
		t.Error("it doesn't keep what was chosen")
	}
	r.do(`document.getElementById("more").click(); [...document.querySelectorAll("#more-periods button")].at(-1).click();
		document.getElementById("show-more").click(); document.getElementById("cookies").click(); document.getElementById("site_settings").click(); 1`)
	if got := r.eval(chips); got != "Last 15 min,Last hour,Last 24 hours,All time*,More" {
		t.Error("the times are", got)
	}
	if got := text("download_history"); !strings.Contains(got, "1 item") {
		t.Error("of all time:", got)
	}
	del()
	list, _ = st.WebDownloads(ctx, 10)
	told, _ = st.WebSiteSettings(ctx)
	sites, _ := st.WebOrigins(ctx, time.Time{})
	if len(list) != 0 || len(told) != 0 || jar.Count() != 0 || len(sites) != 0 {
		t.Errorf("left are %v, %v, %d cookies, %q", list, told, jar.Count(), sites)
	}
	if left, err := st.WebCookiesLoad(ctx, now.UnixMilli()); err != nil || len(left) != 0 {
		t.Errorf("the store has %d cookies, %v", len(left), err)
	}
	win.selectTab(0)
	r.run()
	if got := r.eval(`localStorage.length + " " + sessionStorage.length`); got != "0 0" {
		t.Error("the open page has", got)
	}
	if got := r.value(clearPeriod); got != "4" {
		t.Error("the time kept is", got)
	}

	win.tab().navigate(clearURL+"?period=4&cookies=on", true) // not from the dialog
	r.run()
	if win.tab().clearing {
		t.Error("a page can delete data")
	}
}
