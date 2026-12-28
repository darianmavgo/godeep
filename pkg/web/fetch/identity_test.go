package fetch

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/mode"
)

// rawServer answers all requests with a line, and keeps what they are, byte for byte.
func rawServer(t *testing.T) (address string, last func() string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var b strings.Builder
				one := make([]byte, 1)
				for !strings.HasSuffix(b.String(), "\r\n\r\n") {
					if _, err := c.Read(one); err != nil {
						return
					}
					b.Write(one)
				}
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nAccess-Control-Allow-Origin: *\r\nCache-Control: no-store\r\nConnection: close\r\nContent-Length: 2\r\n\r\nok")
				got <- strings.ReplaceAll(b.String(), l.Addr().String(), "HOST")
			}()
		}
	}()
	return "http://" + l.Addr().String(), func() string { return <-got }
}

// sentWith sends the kinds of requests that a tab has and gives them as text. id is who
// the tab says it is.
func sentWith(t *testing.T, id *Identity) string {
	m, err := mode.Builtin().Mode("chromium162", "windows")
	if err != nil {
		t.Fatal(err)
	}
	f := &Fetcher{DisableCache: true}
	f.SetMode(m)
	at, last := rawServer(t)
	u, _ := url.Parse(at + "/")
	screen := Screen{Width: 800, Height: 600, Ratio: 1}
	tab := WithScreen(t.Context(), screen)
	if id != nil {
		tab = WithIdentity(tab, id)
	}
	page, a := f.WithDocumentHints(t.Context(), u, nil, false, "", screen)
	if id != nil {
		a.SetIdentity(id)
	}
	frame, _ := f.WithDocumentHints(page, u, nil, true, "", screen)
	var out strings.Builder
	for _, c := range []struct {
		name string
		ctx  context.Context
		r    Request
	}{
		{"document", tab, Request{URL: at + "/", Dest: "document", Mode: "navigate"}},
		{"iframe", page, Request{URL: at + "/f", Dest: "iframe", Mode: "navigate", InitiatorOrigin: at}},
		{"script", page, Request{URL: at + "/s", Dest: "script", Mode: "no-cors", InitiatorOrigin: at}},
		{"image in a frame", frame, Request{URL: at + "/i", Dest: "image", Mode: "no-cors", InitiatorOrigin: at}},
		{"fetch", page, Request{URL: at + "/x", Mode: "cors", InitiatorOrigin: at}},
		{"fetch of a worker", WithWorker(page), Request{URL: at + "/w", Mode: "cors", InitiatorOrigin: at}},
	} {
		if _, err := f.Do(c.ctx, c.r); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out.WriteString("# " + c.name + "\n" + strings.ReplaceAll(last(), "\r\n", "\n"))
	}
	return out.String()
}

// Without an emulated device every request is what it was before there were any:
// testdata/requests.txt was written by the code before (c1d08b80).
func TestRequestsAsThemselves(t *testing.T) {
	want, err := os.ReadFile("testdata/requests.txt")
	if err != nil && os.Getenv("WRITE_REQUESTS") == "" {
		t.Fatal(err)
	}
	got := sentWith(t, nil)
	if os.Getenv("WRITE_REQUESTS") != "" {
		if err := os.WriteFile("testdata/requests.txt", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := strings.ReplaceAll(string(want), "\r\n", "\n"); got != want {
		t.Errorf("requests changed:\n%s\nwant\n%s", got, want)
	}
}

func TestIdentity(t *testing.T) {
	phone := &Identity{UserAgent: "Phone/1", Languages: "de", Hints: &ClientHints{UA: `"Phone";v="1"`, Mobile: "?1", Platform: `"Android"`}}
	got := sentWith(t, phone)
	if n := strings.Count(got, "User-Agent: Phone/1\n"); n != 6 {
		t.Errorf("%d of 6 requests have the name:\n%s", n, got)
	}
	for _, line := range []string{"Accept-Language: de\n", `ec-ch-ua: "Phone";v="1"`, "ec-ch-ua-mobile: ?1", `ec-ch-ua-platform: "Android"`} {
		if n := strings.Count(strings.ToLower(got), strings.ToLower(line)); n != 6 {
			t.Errorf("%d of 6 requests have %s:\n%s", n, line, got)
		}
	}
	if got := sentWith(t, &Identity{UserAgent: "iPhone"}); strings.Contains(strings.ToLower(got), "sec-ch-ua") {
		t.Errorf("hints without any:\n%s", got)
	}
}
