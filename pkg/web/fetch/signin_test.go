package fetch

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"net/url"

	"bytes"
	"github.com/darianmavgo/gomium/web/debuglog"
)

// The examples of RFC 7616 (3.9.1) and RFC 2617 (3.5).
func TestDigest(t *testing.T) {
	c := challenge{scheme: "digest", realm: "http-auth@example.org", nonce: "7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v", opaque: "FQhe/qaU925kfnzjCev0ciny7QMkPqMAFRtzCUYo5tdS", qop: true}
	const cnonce = "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ"
	for alg, want := range map[string]string{"MD5": "8ca523f5e9506fed4657c9700eebdbec", "SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1"} {
		c.algorithm = alg
		if got := c.digest("GET", "/dir/index.html", "Mufasa", "Circle of Life", cnonce, 1); !strings.Contains(got, `response="`+want+`"`) {
			t.Errorf("%s: %s", alg, got)
		}
	}
	old := challenge{scheme: "digest", realm: "testrealm@host.com", nonce: "dcd98b7102dd2f0e8b11d0f600bfb0c093", opaque: "5ccc069c403ebaf9f0171e9517f40e41", qop: true}
	want := `Digest username="Mufasa", realm="testrealm@host.com", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", uri="/dir/index.html", response="6629fae49393a05397450978507c4ef1", opaque="5ccc069c403ebaf9f0171e9517f40e41", qop=auth, nc=00000001, cnonce="0a4f113b"`
	if got := old.digest("GET", "/dir/index.html", "Mufasa", "Circle Of Life", "0a4f113b", 1); got != want {
		t.Errorf("%s", got)
	}
}

func TestChallenges(t *testing.T) {
	for line, want := range map[string]challenge{
		`Basic realm="a, \"b\""`: {scheme: "basic", realm: `a, "b"`},
		`Basic`:                  {scheme: "basic"},
		`Negotiate, Basic realm="x", Digest realm="y", nonce="n", qop="auth-int,auth"`: {scheme: "digest", realm: "y", nonce: "n", qop: true},
		`Digest realm="y", Basic realm="x"`:                                            {scheme: "basic", realm: "x"}, // a digest needs a nonce
		`Digest realm="y", nonce="n", algorithm=other`:                                 {},
		`Bearer`: {},
	} {
		if got, _ := challenges(http.Header{"Www-Authenticate": {line}}); got != want {
			t.Errorf("%s: %+v", line, got)
		}
	}
}

func FuzzChallenges(f *testing.F) {
	f.Add(`Negotiate, Basic realm="x", Digest realm="y", nonce="n", qop="auth-int,auth"`)
	f.Add(`Basic realm="\`)
	f.Fuzz(func(t *testing.T, line string) { challenges(http.Header{"Www-Authenticate": {line}}) })
}

// A server's question goes to the person once, the answer to what is below, a
// refused one leads to another question, and no answer to the server's page.
func TestSignIn(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.URL.Path+" "+r.Header.Get("Authorization"))
		user, pass, _ := r.BasicAuth()
		if strings.HasPrefix(r.URL.Path, "/a/") && (user != "ann" || pass != "right") {
			w.Header().Set("WWW-Authenticate", `Basic realm="The A"`)
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1"})
			w.WriteHeader(401)
			io.WriteString(w, "no entry")
			return
		}
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, "in "+string(b))
	}))
	defer srv.Close()
	f := New()
	answers, asked := []string{"wrong", "right"}, []SignIn{}
	ctx := WithSignIn(t.Context(), func(_ context.Context, s SignIn) (string, string, bool) {
		asked = append(asked, s)
		if len(answers) == 0 {
			return "", "", false
		}
		a := answers[0]
		answers = answers[1:]
		return "ann", a, true
	})
	do := func(r Request) string {
		t.Helper()
		r.URL = strings.Replace(r.URL, "SRV", srv.URL, 1)
		res, err := f.Do(ctx, r)
		if res == nil {
			t.Fatal(err)
		}
		return string(res.Body)
	}
	if got := do(Request{Method: "POST", URL: "SRV/a/b/one", Body: []byte("form")}); got != "in form" || len(asked) != 2 {
		t.Errorf("%q after %d questions", got, len(asked))
	}
	if q := asked[0]; q.Realm != "The A" || q.Scheme != "basic" || q.Origin != srv.URL || !q.Page {
		t.Errorf("the question: %+v", q)
	}
	sent = nil
	if got := do(Request{URL: "SRV/a/b/two"}); got != "in " || len(sent) != 1 || !strings.Contains(sent[0], "Basic ") {
		t.Errorf("below it: %q, %q", got, sent)
	}
	sent = nil
	if got := do(Request{URL: "SRV/a/three"}); got != "in " || len(asked) != 2 || len(sent) != 2 || sent[0] != "/a/three " {
		t.Errorf("the same realm elsewhere: %q, %q", got, sent)
	}
	sent = nil
	if do(Request{URL: "SRV/free"}); sent[0] != "/free " {
		t.Errorf("another place gets %q", sent)
	}
	if do(Request{URL: "SRV/a/four", OmitCredentials: true}); len(asked) != 2 || strings.Contains(sent[len(sent)-1], "Basic") {
		t.Error("without credentials it asked, or sent them")
	}
	f.ForgetSignIns()
	if got := do(Request{URL: "SRV/a/five"}); got != "no entry" || len(asked) != 3 {
		t.Errorf("no answer: %q", got)
	}
	do(Request{URL: "SRV/a/six", Mode: "no-cors", Dest: "image", InitiatorOrigin: "http://127.0.0.1:1"})
	if len(asked) != 3 {
		t.Error("another site's picture asks")
	}
	sent = nil
	if got := do(Request{URL: strings.Replace("SRV/a/seven", "SRV", strings.Replace(srv.URL, "//", "//ann:right@", 1), 1)}); got != "in " || len(asked) != 3 || sent[0] != "/a/seven " {
		t.Errorf("from the address: %q, %q", got, sent)
	}
	if u, _ := url.Parse(srv.URL + "/a/x"); len(f.Cookies.CookiesInPartition(u, "", true, true, "GET")) != 1 {
		t.Error("the cookie of the 401 is lost")
	}
}

// A redirect to another origin gets no password, neither that of the address, nor
// one that the person gave, nor a script's Authorization.
func TestSignInRedirect(t *testing.T) {
	var got []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization")+r.Header.Get("Referer"))
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "authorization")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := r.BasicAuth(); !ok && r.URL.Path != "/script" {
			w.Header().Set("WWW-Authenticate", `Basic realm="A"`)
			w.WriteHeader(401)
			return
		}
		http.Redirect(w, r, other.URL+"/", http.StatusFound)
	}))
	defer srv.Close()
	f := New()
	var log bytes.Buffer
	f.SetDebug(debuglog.New(&log, "test"))
	ctx := WithSignIn(t.Context(), func(context.Context, SignIn) (string, string, bool) { return "ann", "hunter2", true })
	for _, r := range []Request{
		{URL: strings.Replace(srv.URL, "//", "//ann:hunter2@", 1) + "/a"},
		{URL: srv.URL + "/a"},
		{URL: srv.URL + "/script", Mode: "cors", Credentials: "same-origin", InitiatorOrigin: srv.URL, Referrer: srv.URL + "/", Header: http.Header{"Authorization": {"Basic YW5uOmh1bnRlcjI="}}},
	} {
		got = nil
		if _, err := f.Do(ctx, r); err != nil {
			t.Error(r.URL, err)
		}
		if all := strings.Join(got, " "); all == "" && len(got) == 0 || strings.Contains(all, "Basic") || strings.Contains(all, "hunter2") {
			t.Errorf("%s: the other origin got %q", r.URL, got)
		}
	}
	if s := log.String(); s == "" || strings.Contains(s, "hunter2") || strings.Contains(s, "YW5uOmh1bnRlcjI") {
		t.Errorf("the debug log: %s", s)
	}
}
