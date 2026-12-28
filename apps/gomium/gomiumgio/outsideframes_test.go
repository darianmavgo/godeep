//go:build !godeep

package gomiumgio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// framesServer has pages whose frames go where no page comes from.
func framesServer(t *testing.T) (near, far string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/none":
			w.WriteHeader(http.StatusNoContent)
		case "/reset":
			w.WriteHeader(http.StatusResetContent)
		case "/file":
			w.Header().Set("Content-Disposition", "attachment; filename=x.bin")
			_, _ = w.Write([]byte("x"))
		case "/drop":
			panic(http.ErrAbortHandler)
		case "/a/b/slow.css":
			time.Sleep(100 * time.Millisecond)
			w.Header().Set("Content-Type", "text/css")
		case "/a/b/f":
			_, _ = w.Write([]byte(`<link rel=stylesheet href=slow.css><p>f`))
		case "/f":
			_, _ = w.Write([]byte(`<title>f</title><script>onmessage = e => e.source.postMessage("here " + e.data, "*")</script>`))
		default:
			_, _ = w.Write([]byte(`<title>page</title><p>page`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
}

// framed is a page with the iframe x, which shows src. in is the session of that, the page's
// too if it is of the same site.
func (a *attached) framed(page, src string) (session, in string) {
	a.value("", "Target.setDiscoverTargets", `{"discover":true}`)
	a.value("", "Target.setAutoAttach", tabsFirst)
	_, s := a.tab(`{"url":"` + page + `"}`)
	a.becomes(s, "document.readyState + document.title", "completepage")
	a.value(s, "Page.enable", "")
	a.value(s, "Network.enable", "")
	a.value(s, "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	a.value(s, "Runtime.evaluate", `{"expression":"window.loads = 0; window.said = ''; onmessage = e => said = e.data; x = document.createElement('iframe'); x.onload = () => loads++; x.src = '`+src+`'; document.body.append(x), 0"}`)
	a.becomes(s, "String(loads)", "1")
	if strings.Contains(src, "localhost") {
		m := a.next("a session for the frame", func(m message) bool { return m.Method == "Target.attachedToTarget" && m.Session == s })
		in = part(m.Params, "sessionId")
		a.value(in, "Page.enable", "")
		a.value(in, "Network.enable", "")
		return s, in
	}
	return s, s
}

// An answer without a page, and one that is a file, leave a frame as it was.
func TestOutsideFrameStays(t *testing.T) {
	near, far := framesServer(t)
	for _, c := range []struct{ from, to string }{
		{near + "/f", near + "/none"}, {near + "/f", near + "/reset"}, {near + "/f", near + "/file"}, {near + "/f", far + "/none"},
		{far + "/f", far + "/none"}, {far + "/f", near + "/none"}, {far + "/f", far + "/file"},
	} {
		t.Run(strings.TrimPrefix(c.from, "http://")+" "+c.to[strings.LastIndex(c.to, "/")+1:], func(t *testing.T) {
			a := attachTo(t, "about:blank")
			s, in := a.framed(near+"/", c.from)
			a.value("", "Browser.setDownloadBehavior", `{"behavior":"deny"}`)
			a.value(s, "Runtime.evaluate", `{"expression":"x.src = '`+c.to+`', 0"}`)
			end := a.next("the end of the request", func(m message) bool {
				if strings.HasPrefix(part(m.Params, "frame", "url"), c.to) || m.Method == "Target.detachedFromTarget" {
					t.Errorf("%s: %s", m.Method, m.Params)
				}
				return m.Session == in && m.Method == "Network.loadingFailed" && part(m.Params, "type") == "Document"
			})
			if why := part(end.Params, "errorText"); why != "net::ERR_ABORTED" {
				t.Errorf("it ends with %q", why)
			}
			a.next("the end of the load", func(m message) bool { return m.Method == "Page.frameStoppedLoading" && m.Session == in })
			a.value(s, "Runtime.evaluate", `{"expression":"x.contentWindow.postMessage('still', '*')"}`)
			a.becomes(s, "said + ' ' + loads", "here still 1")
		})
	}
}

// A frame whose load fails is a target of its own, or stays one, and shows the browser's page.
func TestOutsideFrameFails(t *testing.T) {
	near, far := framesServer(t)
	for _, c := range []struct{ name, from, to string }{
		{"near", near + "/f", near + "/drop"}, {"far", far + "/f", far + "/drop"}, {"far to near", far + "/f", near + "/drop"}, {"near to far", near + "/f", far + "/drop"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := attachTo(t, "about:blank")
			s, in := a.framed(near+"/", c.from)
			was := a.value(s, "Runtime.evaluate", `{"expression":"String(history.length)"}`, "result", "value")
			a.value(s, "Runtime.evaluate", `{"expression":"x.src = '`+c.to+`', 0"}`)
			if in != s {
				m := a.next("the frame's new page", func(m message) bool {
					if m.Method == "Target.detachedFromTarget" {
						t.Error("the session has ended")
					}
					return m.Method == "Page.frameNavigated" && m.Session == in
				})
				if part(m.Params, "frame", "url") != "chrome-error://chromewebdata/" || part(m.Params, "frame", "unreachableUrl") != c.to {
					t.Errorf("the page is told %s", m.Params)
				}
			} else {
				a.next("a session for the frame", func(m message) bool { return m.Method == "Target.attachedToTarget" && m.Session == s })
			}
			a.becomes(s, "loads + ' ' + x.contentDocument + ' ' + (history.length - "+was+")", "2 null 1")
			if tree := string(a.ask(s, "Page.getFrameTree", "").Result); strings.Contains(tree, "childFrames") {
				t.Errorf("the page still has the frame: %s", tree)
			}
		})
	}
}

// What a client asks once it hears of a frame's new page is asked of that one.
func TestOutsideFrameHere(t *testing.T) {
	near, _ := framesServer(t)
	a := attachTo(t, "about:blank")
	s, _ := a.framed(near+"/", "about:blank")
	for range 5 {
		a.value(s, "Runtime.evaluate", `{"expression":"x.src = '`+near+`/a/b/f', 0"}`)
		a.next("the frame's new page", func(m message) bool {
			return m.Method == "Page.frameNavigated" && strings.HasSuffix(part(m.Params, "frame", "url"), "/a/b/f")
		})
		if got := a.value(s, "Runtime.evaluate", `{"expression":"new frames[0].Request('sub').url + ' ' + x.contentDocument.URL"}`, "result", "value"); got != near+"/a/b/sub "+near+"/a/b/f" {
			t.Errorf("the frame has %s", got)
		}
	}
}
