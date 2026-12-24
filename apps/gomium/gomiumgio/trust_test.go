package gomiumgio

import (
	"io"
	"net/http"
	"testing"
	"time"
)

// A site whose certificate is wrong isn't shown, nor sent anything, and neither
// is a file from it.
func TestSecurityCertificates(t *testing.T) {
	s := newWebSite(t)
	for _, name := range []string{"expired.test", "unknown.test", "wrong.test"} {
		t.Run(name, func(t *testing.T) {
			s.page(name+"/", `<!doctype html><title>shown</title>`)
			s.at(name+"/lib.js", script(`document.title = "ran"`))
			s.page("app.test/", `<!doctype html><title>page</title><script src="https://`+name+`/lib.js"></script><form method=post action="https://`+name+`/"><input id=pw name=pw><button id=go>Go</button></form>`)
			b := s.open(t, s.profile(), "https://"+name+"/")
			defer b.quit()
			w := b.win.tab()
			if !b.wait(5*time.Second, func() bool { return !w.loading }) || w.err == nil {
				t.Errorf("no error; the title is %q", w.title())
			} else {
				t.Log(w.err)
			}
			w.navigate("https://app.test/", true)
			b.title("page")
			b.write("pw", "secret")
			b.click("go")
			b.wait(5*time.Second, func() bool { return !w.loading && w.err != nil })
			for _, how := range []string{"GET", "POST"} {
				if got := s.asked(how + " https://" + name); len(got) > 0 {
					t.Errorf("asked %v", got)
				}
			}
		})
	}
}

// A site that once said it is only for https is never asked over http again.
func TestSecurityHSTS(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><title>safe</title>`, "Strict-Transport-Security", "max-age=1000; includeSubDomains")
	s.page("www.app.test/", `<!doctype html><title>below</title>`)
	s.page("bank.test/", `<!doctype html><title>bank</title>`, "Strict-Transport-Security", "max-age=1000")
	b := s.open(t, s.profile(), "http://bank.test/") // said over http, it doesn't count
	b.title("bank")
	b.win.tab().navigate("https://app.test/", true)
	b.title("safe")
	b.win.tab().navigate("http://www.app.test/", true)
	b.title("below")
	b.win.tab().navigate("http://app.test/", true)
	b.title("safe")
	if n := s.pages("http://"); n != 1 {
		t.Errorf("asked over http: %v", s.asked("GET http://"))
	}
}

// What scripts may read of a canvas with another site's picture, and of what
// another site keeps.
func TestSecurityStorage(t *testing.T) {
	s := newWebSite(t)
	pixel := "GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x01D\x00;"
	pic := func(headers ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/gif")
			for i := 0; i+1 < len(headers); i += 2 {
				w.Header().Set(headers[i], headers[i+1])
			}
			_, _ = io.WriteString(w, pixel)
		}
	}
	s.at("app.test/p.gif", pic())
	s.at("cdn.test/p.gif", pic())
	s.at("cdn.test/open.gif", pic("Access-Control-Allow-Origin", "*"))
	s.page("bank.test/keep", `<!doctype html><script>localStorage.secret = "12"; sessionStorage.secret = "12"; indexedDB.open("secret").onsuccess = () => document.title = "kept"</script>`)
	draw := func(src, cors string) string {
		return `const i = new Image(); ` + cors + `i.onload = () => { const c = document.createElement("canvas"); const x = c.getContext("2d"); x.drawImage(i, 0, 0);
			say([no(() => x.getImageData(0, 0, 1, 1)), no(() => c.toDataURL())]); }; i.onerror = () => say("not shown"); i.src = "` + src + `"`
	}
	s.run(t, []check{
		{"own picture", draw("/p.gif", ""), "allowed,allowed"},
		{"another site's picture", draw("https://cdn.test/p.gif", ""), "SecurityError,SecurityError"},
		{"with permission", draw("https://cdn.test/open.gif", `i.crossOrigin = ""; `), "allowed,allowed"},
		{"asked, without permission", draw("https://cdn.test/p.gif", `i.crossOrigin = ""; `), "not shown"},
	})
	b := s.open(t, s.profile(), "https://bank.test/keep")
	b.title("kept")
	s.page("app.test/look", `<!doctype html><script>indexedDB.databases().then((d) => document.title = "sees " + [localStorage.secret, sessionStorage.secret, d.length])</script>`)
	b.win.tab().navigate("https://app.test/look", true)
	b.title("sees ,,0")
}
