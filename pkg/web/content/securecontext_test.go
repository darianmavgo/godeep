package content

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// Which documents are secure contexts, and what the others lack, is as in a
// running Chromium 162.
func TestSecureContexts(t *testing.T) {
	const tell = `<script>parent.postMessage([location.search.slice(1) || name, isSecureContext], "*")</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path != "/" {
			_, _ = w.Write([]byte(tell))
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><body><script>
const got = {}; onmessage = (e) => { got[e.data[0]] = e.data[1]; };
const tell = ` + "`" + strings.ReplaceAll(tell, "</", `<\/`) + "`" + `, port = ":" + location.port;
const frame = (name, o) => { const f = document.createElement("iframe"); f.name = name; Object.assign(f, o); document.body.append(f); return f; };
got.blank = frame("blank", {}).contentWindow.isSecureContext;
frame("srcdoc", { srcdoc: tell }); frame("sandbox", { srcdoc: tell, sandbox: "allow-scripts" });
frame("data", { src: "data:text/html," + encodeURIComponent(tell) });
frame("blob", { src: URL.createObjectURL(new Blob([tell], { type: "text/html" })) });
frame("", { src: "http://localhost" + port + "/f?local" }); frame("", { src: "http://plain.test" + port + "/f?plain" }); frame("", { src: "http://127.0.0.2" + port + "/f?loop" });
new Worker(URL.createObjectURL(new Blob(["postMessage(['worker', isSecureContext + ' ' + typeof caches + ' ' + typeof navigator.locks + ' ' + typeof FileSystemSyncAccessHandle])"]))).onmessage = onmessage;
const has = [typeof navigator.mediaDevices, typeof navigator.webkitGetUserMedia, typeof navigator.serviceWorker, typeof crypto.randomUUID, typeof crypto.subtle, typeof caches, typeof ServiceWorker, typeof VideoDecoder, typeof GPUMapMode].join();
navigator.permissions.query({ name: "geolocation" }).then((s) => { got.asked = s.state; });
</script>`))
	}))
	defer srv.Close()
	at := srv.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(at)
	f := fetch.New()
	f.Client, f.Dial = nil, func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp4", at)
	}
	const secure = "function,object,function,object,object,function,function,object"
	for host, want := range map[string]string{
		"plain.test": `{"asked":"denied","blank":false,"blob":false,"data":false,"local":false,"loop":false,"plain":false,"sandbox":false,"srcdoc":false,"worker":"false undefined undefined undefined"} ` + strings.Repeat("undefined,", 8) + "undefined",
		"127.0.0.1":  `{"asked":"prompt","blank":true,"blob":true,"data":true,"local":true,"loop":true,"plain":false,"sandbox":true,"srcdoc":true,"worker":"true object object function"} object,` + secure,
	} {
		p, err := LoadWithOptions(t.Context(), "http://"+host+":"+port+"/", Options{Fetcher: f, WallClock: true, ViewportWidth: 400, ViewportHeight: 300})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for end := time.Now().Add(15 * time.Second); got != want && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.Tick()
			got, _ = p.EvalV8(t.Context(), `JSON.stringify(got, Object.keys(got).sort()) + " " + has`)
		}
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s\nconsole: %v", host, got, want, p.Console)
		}
		_ = p.Close()
	}
}
