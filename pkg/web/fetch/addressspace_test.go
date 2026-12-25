package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAddressSpace(t *testing.T) {
	for a, want := range map[string]string{
		"127.0.0.1": "loopback", "127.9.9.9": "loopback", "0.0.0.0": "loopback", "0.1.2.3": "local",
		"10.1.2.3": "local", "172.16.0.1": "local", "172.31.255.255": "local", "172.32.0.1": "", "192.168.4.1": "local",
		"192.169.0.1": "", "169.254.1.1": "local", "100.64.0.1": "local", "100.128.0.1": "", "8.8.8.8": "",
		"::1": "loopback", "::": "loopback", "::ffff:192.168.1.1": "local", "::ffff:8.8.8.8": "",
		"fd00::1": "local", "fe80::1%eth0": "local", "2606:4700::1111": "", "2001:db8::1": "local",
	} {
		if got := addressSpace(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: %q, want %q", a, got, want)
		}
	}
	for h, want := range map[string]string{"localhost": "loopback", "a.LOCALHOST.": "loopback", "10.0.0.1": "local", "example.com": ""} {
		if got := hostSpace(h); got != want {
			t.Errorf("%s: %q, want %q", h, got, want)
		}
	}
}

// Names lead to a server of this machine, as a name in the DNS can.
func TestLocalNetwork(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "max-age=600")
	}))
	defer srv.Close()
	at := srv.Listener.Addr().String()
	f := New()
	defer f.Close()
	f.Client, f.Dial = nil, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, at)
	}
	ask := func(from, to, mode, dest string) error {
		_, err := f.Do(t.Context(), Request{URL: to, InitiatorOrigin: from, Mode: mode, Dest: dest})
		return err
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrLocalNetwork) || !errors.Is(err, ErrCORS) || !strings.Contains(err.Error(), "`loopback` address space") {
			t.Errorf("%s: %v", what, err)
		}
	}
	const page = "http://page.example"
	refused("address", ask(page, srv.URL+"/a", "cors", "empty"))
	refused("name", ask(page, "http://name.example/a", "no-cors", "image"))
	refused("frame", ask(page, "http://name.example/a", "navigate", "iframe"))
	refused("no origin", ask("null", "http://name.example/a", "cors", "empty"))
	refused("its own name", ask(page, page+"/a", "cors", "empty"))
	if n := asked.Load(); n != 0 {
		t.Fatalf("the server got %d requests", n)
	}

	for _, err := range []error{
		ask("", "http://name.example/a", "", ""),                   // typed
		ask(page, "http://name.example/b", "navigate", "document"), // a link
		ask("http://192.168.1.1", "http://name.example/c", "no-cors", "image"),
		ask("http://name.example", "http://name.example/d", "same-origin", "empty"), // which is local by now
		ask("http://name.example", "http://other.example/e", "no-cors", "image"),
	} {
		if err != nil {
			t.Error(err)
		}
	}
	// What is kept, and the connections that are open, are no way in.
	n := asked.Load()
	refused("kept", ask(page, "http://name.example/c", "no-cors", "image"))
	refused("open connection", ask(page, "http://name.example/new", "no-cors", "image"))
	if asked.Load() != n {
		t.Error("the server was asked")
	}

	// A host that was public once isn't local, wherever it points now.
	f.hosts.add("name.example", "")
	refused("was public", ask("http://name.example", "http://other.example/f", "cors", "empty"))
}

// A secure page may have what its own origin has, wherever that is, but not
// what that leads to.
func TestLocalNetworkRedirect(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "https://www.example.com/x", http.StatusFound)
		}
	}))
	defer srv.Close()
	f := New()
	defer f.Close()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	roots := srv.Client().Transport.(*http.Transport).TLSClientConfig
	public := &http.Transport{DialContext: f.publicOnly(dial), TLSClientConfig: roots}
	local := &http.Transport{DialContext: f.noting(dial), TLSClientConfig: roots.Clone()}
	f.Client = &http.Client{Transport: &wrappedTransport{base: public, fn: f.wrapRoundTrip(spaced{f, apart{RoundTripper: public}, apart{RoundTripper: local}, nil})}}
	f.wrappedClient = f.Client
	f.hosts.add("example.com", "") // which it was when the page came
	ask := func(path string) error {
		_, err := f.Do(t.Context(), Request{URL: "https://example.com" + path, InitiatorOrigin: "https://example.com", Mode: "no-cors", Dest: "image"})
		return err
	}
	if err := ask("/x"); err != nil {
		t.Error(err)
	}
	if err := ask("/away"); !errors.Is(err, ErrLocalNetwork) {
		t.Error(err)
	}
	if n := asked.Load(); n != 2 {
		t.Errorf("%d requests", n)
	}
}

func TestDialer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f := New()
	defer f.Close()
	at := l.Addr().String()
	to := &url.URL{Scheme: "ws", Host: at}
	for from, ok := range map[string]bool{"https://page.example": false, "http://localhost:3000": true, "file:///x": true} {
		u, _ := url.Parse(from)
		c, err := f.Dialer(WithClient(t.Context(), u), to)(t.Context(), "tcp", at)
		if ok != (err == nil) || !ok && !errors.Is(err, ErrLocalNetwork) {
			t.Errorf("%s: %v", from, err)
		}
		if c != nil {
			_ = c.Close()
		}
	}
}

// What the person allows is asked for once a request needs it, only by a
// secure page, and only for the space that was allowed.
func TestLocalNetworkAsked(t *testing.T) {
	var came atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		came.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}))
	defer srv.Close()
	f := New()
	defer f.Close()
	f.Client, f.Dial = nil, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	var questions []string
	yes := false
	ctx := WithAsk(t.Context(), func(_ context.Context, space string) bool {
		questions = append(questions, space)
		return yes
	})
	do := func(from, to, method string) error {
		_, err := f.Do(ctx, Request{URL: to, Method: method, Body: []byte("x"), InitiatorOrigin: from, Mode: "cors", Dest: "empty", Credentials: "omit"})
		return err
	}
	for i, c := range []struct {
		from, to, method string
		yes, comes       bool
		asked            string
	}{
		{"http://page.example", srv.URL, "GET", true, false, ""},
		{"https://page.example", srv.URL, "GET", false, false, "loopback"},
		{"https://page.example", srv.URL, "GET", true, true, "loopback"},
		{"https://page.example", "http://name.example/", "POST", false, false, "loopback"},
		{"https://page.example", "http://10.1.2.3/", "POST", true, false, "local"}, // leads to this machine, not the network
	} {
		questions, yes = nil, c.yes
		before := came.Load()
		err := do(c.from, c.to, c.method)
		if (err == nil) != c.comes || (came.Load() > before) != c.comes || strings.Join(questions, " ") != c.asked {
			t.Errorf("%d: %v, %d requests, asked %v", i, err, came.Load()-before, questions)
		}
	}
	// A name is known to lead here only once it is dialed; the body goes along.
	yes, questions = true, nil
	u, _ := url.Parse("https://page.example/")
	r, _ := http.NewRequestWithContext(WithClient(ctx, u), "POST", "http://name.example/", strings.NewReader("x"))
	resp, err := f.client().Do(r)
	if err != nil || strings.Join(questions, " ") != "loopback" {
		t.Fatalf("%v, asked %v", err, questions)
	}
	resp.Body.Close()
}
