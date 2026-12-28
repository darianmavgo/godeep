package devtools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNetworkLimits has that bodies are kept within what the client allows, those that came
// first going first, as in Chromium's get-request-post-data.js and get-response-body-eviction.js.
func TestNetworkLimits(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		if r.URL.Path == "/" {
			rw.Header().Set("Content-Type", "text/html")
		}
		_, _ = rw.Write([]byte(strings.Repeat("a", 100)))
	}))
	defer s.Close()
	c := newOwn(t, s.URL+"/")
	send := func(size string) string {
		t.Helper()
		id := ""
		next := c.run(`fetch("/x", {method: "POST", body: "b".repeat(` + size + `)}).then((r) => r.text()); 0`)
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); next = c.run("0") {
			for _, m := range next {
				var e struct {
					Method string
					Params struct{ RequestID string }
				}
				_ = json.Unmarshal([]byte(m), &e)
				switch e.Method {
				case "Network.requestWillBeSent":
					id = e.Params.RequestID
				case "Network.loadingFinished":
					return id
				}
			}
		}
		t.Fatal("the request doesn't end")
		return ""
	}
	is := func(when, method, id, want string) {
		t.Helper()
		if got := strings.Join(c.do(method, `{"requestId":"`+id+`"}`), ""); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	const post, body, none, gone = "Network.getRequestPostData", "Network.getResponseBody", "No post data available for the request", "evicted from inspector cache"
	c.do("Network.enable", `{"maxTotalBufferSize":350,"maxResourceBufferSize":150}`)
	first := send("50")
	is("within the limits", post, first, `"postData":"bbb`)
	is("within the limits", body, first, `{"body":"aaa`)
	long := send("151")
	is("longer than one may be", post, long, none)
	is("its answer isn't", body, long, `{"body":"aaa`)
	is("there is still room", post, first, `"postData":"bbb`)
	send("50")
	is("the first is gone", post, first, none)
	is("the first is gone", body, first, gone)
	is("the second is not", body, long, `{"body":"aaa`)
	c.do("Network.enable", `{"maxTotalBufferSize":10,"enableDurableMessages":true}`)
	is("too long for all together", body, send("5"), `{"body":""`)
	c.do("Network.enable", `{"maxTotalBufferSize":100,"enableDurableMessages":true}`)
	is("there is room again", body, send("5"), `{"body":"aaa`)
}
