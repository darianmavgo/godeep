package content

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// The console tells of requests that another site refused in Chromium's words.
func TestRefusedRequestsInConsole(t *testing.T) {
	var home string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allow := map[string]string{"/many": home + ", " + home, "/bad": "x", "/star": "*", "/nocreds": home, "/wrong": "https://a.test"}[r.URL.Path]
		if r.URL.Path == "/method" || r.URL.Path == "/header" {
			allow = "*"
		}
		if allow != "" {
			w.Header().Set("Access-Control-Allow-Origin", allow)
		}
		if r.URL.Path == "/moved" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			http.Redirect(w, r, "/none", http.StatusFound)
		}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><script>
const no = () => {}, at = "` + other.URL + `";
const go = async () => {
	await fetch(at + "/none").catch(no); await fetch(at + "/many").catch(no); await fetch(at + "/bad").catch(no); await fetch(at + "/wrong").catch(no);
	await fetch(at + "/star", { credentials: "include" }).catch(no); await fetch(at + "/nocreds", { credentials: "include" }).catch(no);
	await fetch(at + "/moved").catch(no); await fetch(at + "/none", { headers: { "x-a": "1" } }).catch(no);
	await fetch(at + "/header", { headers: { "x-a": "1" } }).catch(no); await fetch(at + "/method", { method: "PUT" }).catch(no);
	await new Promise((ok) => { const x = new XMLHttpRequest(); x.open("GET", at + "/star"); x.withCredentials = true; x.onerror = ok; x.send(); });
	window.done = true;
};
go();</script>`))
	}))
	defer srv.Close()
	home = srv.URL
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, _ := p.EvalV8(t.Context(), `String(window.done)`); got == "true" {
			break
		}
	}
	var got []string
	for _, c := range p.Console {
		if strings.HasPrefix(c.Text, "Access to ") {
			got = append(got, strings.NewReplacer(other.URL, "B", home, "A").Replace(c.Text))
		}
	}
	const by, pre = " from origin 'A' has been blocked by CORS policy: ", "Response to preflight request doesn't pass access control check: "
	const none, valid = "No 'Access-Control-Allow-Origin' header is present on the requested resource.", " Have the server send the header with a valid value."
	const star = "The value of the 'Access-Control-Allow-Origin' header in the response must not be the wildcard '*' when the request's credentials mode is 'include'."
	want := []string{
		"Access to fetch at 'B/none'" + by + none,
		"Access to fetch at 'B/many'" + by + "The 'Access-Control-Allow-Origin' header contains multiple values 'A, A', but only one is allowed." + valid,
		"Access to fetch at 'B/bad'" + by + "The 'Access-Control-Allow-Origin' header contains the invalid value 'x'." + valid,
		"Access to fetch at 'B/wrong'" + by + "The 'Access-Control-Allow-Origin' header has a value 'https://a.test' that is not equal to the supplied origin." + valid,
		"Access to fetch at 'B/star'" + by + star,
		"Access to fetch at 'B/nocreds'" + by + "The value of the 'Access-Control-Allow-Credentials' header in the response is '' which must be 'true' when the request's credentials mode is 'include'.",
		"Access to fetch at 'B/none' (redirected from 'B/moved')" + by + none,
		"Access to fetch at 'B/none'" + by + pre + none,
		"Access to fetch at 'B/header'" + by + "Request header field x-a is not allowed by Access-Control-Allow-Headers in preflight response.",
		"Access to fetch at 'B/method'" + by + "Method PUT is not allowed by Access-Control-Allow-Methods in preflight response.",
		"Access to XMLHttpRequest at 'B/star'" + by + star + " The credentials mode of requests initiated by the XMLHttpRequest is controlled by the withCredentials attribute.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
