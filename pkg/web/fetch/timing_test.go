package fetch

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"godeep/pkg/web/cookies"
)

// recorded keeps what comes over each connection, in the order they were opened.
type recorded struct {
	net.Listener
	mu  sync.Mutex
	all []*bytes.Buffer
}

func (l *recorded) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b := new(bytes.Buffer)
	l.all = append(l.all, b)
	return &recordedConn{c, l, b}, nil
}

type recordedConn struct {
	net.Conn
	l *recorded
	b *bytes.Buffer
}

func (c *recordedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.l.mu.Lock()
	defer c.l.mu.Unlock()
	c.b.Write(p[:n])
	return n, err
}

// TestWatchSendsTheSame: each byte that goes out, and over which connection, is the same
// without developer tools, with those that don't listen, and with those that do.
func TestWatchSendsTheSame(t *testing.T) {
	run := func(how string) string {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/move":
				http.Redirect(rw, r, "/there", http.StatusFound)
			case "/kept":
				rw.Header().Set("Cache-Control", "max-age=100")
			}
			rw.Header().Add("Set-Cookie", "a=1; Path=/")
			io.WriteString(rw, "hello")
		}))
		l := &recorded{Listener: srv.Listener}
		srv.Listener = l
		srv.Start()
		defer srv.Close()
		f := New()
		f.SetCookieJar(cookies.NewCookieJar())
		ctx := t.Context()
		if how != "none" {
			w := new(Watch)
			if how == "listening" {
				defer w.Listen(func(any) {})()
			}
			ctx = WithWatch(ctx, w)
		}
		for _, r := range []Request{
			{URL: "/", Unasked: true}, {URL: "/a.css", Dest: "style", Mode: "no-cors"}, {URL: "/move", Dest: "empty", Mode: "cors"},
			{URL: "/post", Method: "POST", Body: []byte("x=1"), Dest: "empty", Mode: "cors"}, {URL: "/kept", Dest: "image", Mode: "no-cors"}, {URL: "/kept", Dest: "image", Mode: "no-cors"},
		} {
			r.URL = srv.URL + r.URL
			if r.Dest != "" {
				r.Referrer = srv.URL + "/"
			}
			if _, err := f.Do(ctx, r); err != nil {
				t.Fatal(how, err)
			}
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		var s []string
		for _, b := range l.all {
			s = append(s, strings.ReplaceAll(b.String(), strings.TrimPrefix(srv.URL, "http://"), "HOST"))
		}
		return strings.Join(s, "\n=== another connection\n")
	}
	none := run("none")
	if n := strings.Count(none, " HTTP/1.1\r\n"); n < 6 {
		t.Fatalf("%d requests:\n%s", n, none)
	}
	for _, how := range []string{"there", "listening"} {
		if got := run(how); got != none {
			t.Errorf("with a watch that is %s:\n%s\nwithout:\n%s", how, got, none)
		}
	}
}
