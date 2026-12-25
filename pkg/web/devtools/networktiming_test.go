package devtools

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestTiming has a page request what Chromium 162 was measured with, and compares
// which parts there were, their order, the connections and the sizes.
func TestTiming(t *testing.T) {
	serve := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(rw, `<!doctype html><title>x</title><script></script>`)
		case "/redirect":
			http.Redirect(rw, r, "/target", 302)
		case "/withpre":
			rw.Header().Set("Access-Control-Allow-Origin", "*")
			rw.Header().Set("Access-Control-Allow-Methods", "PUT")
			rw.Header().Set("Access-Control-Allow-Headers", "x-a")
		case "/cached":
			rw.Header().Set("Cache-Control", "max-age=100")
			io.WriteString(rw, "kept")
		case "/gz":
			rw.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(rw)
			io.WriteString(z, strings.Repeat("many words ", 2000))
			z.Close()
		case "/slow":
			for range 3 {
				io.WriteString(rw, "part of it ")
				rw.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
			}
		default:
			rw.Header().Set("Content-Type", "text/plain")
			io.WriteString(rw, "server "+r.Method+" "+r.URL.Path+"  ")
		}
	})
	srv := httptest.NewServer(serve)
	defer srv.Close()
	b := newTab(t, "about:blank")
	b.Navigate(srv.URL + "/")
	type response struct {
		URL                    string
		Timing                 map[string]float64
		ConnectionReused       bool
		ConnectionID           int64
		RemoteIPAddress        string
		EncodedDataLength      int
		FromDiskCache          bool
		SecurityDetails        map[string]any
		AlternateProtocolUsage string
	}
	type params struct {
		RequestID         string
		Response          *response
		RedirectResponse  *response
		EncodedDataLength int
	}
	var got []string
	answers, sizes, path := map[string]*response{}, map[string]int{}, map[string]string{}
	done := false
	s := NewSession(b, func(m []byte) {
		var e struct {
			Method string
			Params params
		}
		if json.Unmarshal(m, &e) != nil {
			return
		}
		for i, r := range []*response{e.Params.RedirectResponse, e.Params.Response} {
			if r == nil || e.Method != []string{"Network.requestWillBeSent", "Network.responseReceived"}[i] {
				continue
			}
			p := r.URL[strings.LastIndex(r.URL, "/"):]
			if strings.HasSuffix(e.Params.RequestID, ".preflight") {
				p += " preflight"
			}
			if answers[p] != nil {
				p += " again"
			}
			got = append(got, p)
			answers[p], path[e.Params.RequestID] = r, p
		}
		if e.Method == "Network.loadingFinished" {
			sizes[path[e.Params.RequestID]] = e.Params.EncodedDataLength
			done = done || path[e.Params.RequestID] == "/withpre"
		}
	})
	defer s.Close()
	s.Receive([]byte(`{"id":1,"method":"Network.enable"}`))
	b.tick()
	if _, _, err := b.page.Runtime.EvalText(`(async()=>{const g=async(u,o)=>{const r=await fetch(u,o);await r.text()};await g("/plain");await g("/redirect");await g("/cached");await g("/cached");await g("/gz");await g("/slow");await g(location.origin.replace("127.0.0.1","localhost")+"/withpre",{method:"PUT",headers:{"X-A":"1"}})})()`, "test"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); !done && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
	}
	for _, w := range []struct {
		path        string
		fresh, kept bool
		head, all   int // as Chromium 162 told them
	}{
		{"/redirect", false, false, 144, 0},
		{"/target", false, false, 102, 122},
		{"/cached", false, false, 144, 148},
		{"/cached again", false, true, 0, 0},
		{"/gz", false, false, 100, 193},
		{"/slow", false, false, 125, 178},
		{"/withpre preflight", true, false, 177, 0},
		{"/withpre", false, false, 177, 177},
	} {
		r := answers[w.path]
		if r == nil {
			t.Errorf("%s: nothing told; got %v", w.path, got)
			continue
		}
		v := r.Timing
		if r.ConnectionReused == w.fresh != w.kept || (r.ConnectionID == 0) != w.kept || r.FromDiskCache != w.kept {
			t.Errorf("%s: reused %v, connection %d, kept %v", w.path, r.ConnectionReused, r.ConnectionID, r.FromDiskCache)
		}
		if w.path != "/redirect" && (r.EncodedDataLength != w.head || sizes[w.path] != w.all) {
			t.Errorf("%s: %d and %d bytes, Chromium says %d and %d", w.path, r.EncodedDataLength, sizes[w.path], w.head, w.all)
		}
		order := []string{"sendStart", "sendEnd", "receiveHeadersStart", "receiveHeadersEnd"}
		if w.fresh {
			order = append([]string{"dnsStart", "dnsEnd", "connectStart", "connectEnd"}, order...)
		} else if v["dnsStart"] != -1 || v["connectStart"] != -1 || v["connectEnd"] != -1 {
			t.Errorf("%s: a new connection: %v", w.path, v)
		}
		last := 0.0
		for _, name := range order {
			if at, ok := v[name]; !ok || at < last {
				t.Errorf("%s: %s %v is before what comes before it: %v", w.path, name, at, v)
			}
			last = v[name]
		}
		if len(v) != 19 || v["sslStart"] != -1 || v["requestTime"] <= 0 || v["pushStart"] != 0 || v["workerStart"] != -1 {
			t.Errorf("%s: %d values: %v", w.path, len(v), v)
		}
		if !w.kept && r.RemoteIPAddress != "127.0.0.1" && r.RemoteIPAddress != "[::1]" {
			t.Errorf("%s: from %q", w.path, r.RemoteIPAddress)
		}
	}
	if a, b := answers["/cached"], answers["/withpre"]; a != nil && b != nil && a.ConnectionID == b.ConnectionID {
		t.Error("two connections have one number")
	}
}
