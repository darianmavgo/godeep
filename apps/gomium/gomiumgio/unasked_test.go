package gomiumgio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/apps/gomium"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
)

// TestNothingUnasked opens a site that nobody has answered for, in each mode: what
// Chromium asks the person for is asked for, and a default never counts as their answer.
func TestNothingUnasked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write([]byte(`<!doctype html><title>x</title>`))
	}))
	defer srv.Close()
	for _, name := range []string{"gomium162", "chromium162"} {
		t.Run(name, func(t *testing.T) {
			st := settings.Open(memfs.New("GODEEPDATA"))
			m, err := gomium.ModeHere(t.Context(), st, name)
			if err != nil {
				t.Fatal(err)
			}
			r := openWith(t, st, "about:blank")
			r.win.profile.fetcher.SetMode(m)
			r.win.tab().navigate(srv.URL+"/", true)
			r.run()
			site := fetch.Origin(r.win.tab().web.page.Base)
			tab := r.win.tab()
			for kind := range permissionKinds {
				state := r.win.state(t.Context(), site, kind)
				switch kind {
				case siteSound, content.JavaScript, content.Images, content.Autoplay, content.Cookies: // allowed until forbidden
				case content.Popups, content.MixedScript, content.AutomaticFullscreen: // forbidden until allowed
					if state == "granted" {
						t.Errorf("%s: %s", kind, state)
					}
				case content.KeyboardLock, content.PointerLock: // as the mode says
				default:
					ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
					allowed := tab.ask(ctx, site, kind)
					cancel()
					if state != "prompt" || allowed {
						t.Errorf("%s: %s, allowed without a question: %v", kind, state, allowed)
					}
				}
			}
			for i, call := range []string{
				`navigator.clipboard.readText()`, `Notification.requestPermission()`, `queryLocalFonts()`, `getScreenDetails()`, `IdleDetector.requestPermission()`,
				`new Promise((ok, no) => navigator.geolocation.getCurrentPosition(ok, no))`, `navigator.mediaDevices.getUserMedia({audio: true, video: true})`,
			} {
				name := "got" + strconv.Itoa(i) // an earlier one may end late
				r.eval(name + ` = "waiting"; ` + call + `.then((v) => { ` + name + ` = "got " + v; }, () => { ` + name + ` = "refused"; }); 0`)
				for range 40 {
					r.frame(20*time.Millisecond, r.win.Frame)
					time.Sleep(5 * time.Millisecond)
					if tab.asked.shown != nil || r.eval(name) != "waiting" {
						break
					}
				}
				got := r.eval(name)
				t.Logf("%s: %s, a question: %v", call, got, tab.asked.shown != nil)
				if strings.HasPrefix(got, "got") || got == "waiting" && tab.asked.shown == nil {
					t.Errorf("%s: %s without a question", call, got)
				}
				if tab.asked.shown != nil {
					tab.answer("reset")
				}
				r.frame(20*time.Millisecond, r.win.Frame)
			}
		})
	}
}
