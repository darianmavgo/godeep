package wire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"

	"godeep/pkg/web/mode"
)

func theSettings(t testing.TB) Settings {
	m := mode.Chromium()
	s, err := Of(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// serve starts a server and a client that trusts it and sends as Chromium.
func serve(t testing.TB, h2 bool, h http.HandlerFunc) (*httptest.Server, *http.Client) {
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = h2
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	tr := &http.Transport{ForceAttemptHTTP2: true, DisableCompression: true, TLSClientConfig: trusting(srv), MaxConnsPerHost: 6, MaxIdleConnsPerHost: 6}
	Use(tr, theSettings(t))
	t.Cleanup(tr.CloseIdleConnections)
	return srv, &http.Client{Transport: tr}
}

func trusting(srv *httptest.Server) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{RootCAs: pool}
}

func each(t *testing.T, fn func(t *testing.T, h2 bool)) {
	for _, h2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "http1", true: "http2"}[h2], func(t *testing.T) { fn(t, h2) })
	}
}

// Bodies and headers of all lengths arrive as they were, many at once.
func TestManyAtOnce(t *testing.T) {
	each(t, func(t *testing.T, h2 bool) {
		srv, c := serve(t, h2, func(w http.ResponseWriter, r *http.Request) {
			if (r.ProtoMajor == 2) != h2 {
				t.Errorf("it came by %s", r.Proto)
			}
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			w.Header().Set("X-Own", r.Header.Get("X-Own"))
			w.Header().Set("X-Cookie", r.Header.Get("Cookie"))
			_, _ = w.Write(b)
		})
		var all sync.WaitGroup
		for i := range 60 {
			all.Go(func() {
				size := []int{0, 1, 4095, 70000, 3 << 20}[i%5]
				body := bytes.Repeat([]byte{byte('a' + i%26)}, size)
				var from io.Reader = bytes.NewReader(body)
				if i%2 == 1 {
					from = io.MultiReader(from) // its length isn't known: chunks
				}
				r, _ := http.NewRequest("POST", srv.URL+"/x", from)
				own := strings.Repeat("v", []int{1, 100, 20000, 90000}[i%4]) + fmt.Sprint(i)
				r.Header.Set("X-Own", own)
				r.Header.Set("Cookie", "a=1; b=2; c="+fmt.Sprint(i))
				res, err := c.Do(r)
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				got, err := io.ReadAll(res.Body)
				if err != nil || !bytes.Equal(got, body) {
					t.Errorf("%d: %d bytes back of %d, %v", i, len(got), size, err)
				}
				if res.Header.Get("X-Own") != own || res.Header.Get("X-Cookie") != "a=1; b=2; c="+fmt.Sprint(i) {
					t.Errorf("%d: the headers changed", i)
				}
			})
		}
		all.Wait()
	})
}

func TestCancelAndSlow(t *testing.T) {
	each(t, func(t *testing.T, h2 bool) {
		srv, c := serve(t, h2, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/slow": // a few bytes at a time
				for range 20 {
					_, _ = io.WriteString(w, "piece ")
					w.(http.Flusher).Flush()
					time.Sleep(2 * time.Millisecond)
				}
			case "/never":
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				panic(http.ErrAbortHandler) // with a proper end the client can still see that one
			}
		})
		var all sync.WaitGroup
		for i := range 40 {
			all.Go(func() {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				path := "/slow"
				if i%2 == 0 {
					path = "/never"
					time.AfterFunc(time.Duration(i)*time.Millisecond, cancel)
				}
				r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+path, nil)
				res, err := c.Do(r)
				var b []byte
				if err == nil {
					b, err = io.ReadAll(res.Body)
					res.Body.Close()
				}
				if path == "/slow" && (err != nil || len(b) != 120) {
					t.Errorf("slow: %q %v", b, err)
				}
				if path == "/never" && !errors.Is(err, context.Canceled) {
					t.Errorf("cancelled: %v", err)
				}
			})
		}
		all.Wait()
	})
}

// A server that breaks off, resets a stream or says it goes away.
func TestBreaks(t *testing.T) {
	each(t, func(t *testing.T, h2 bool) {
		srv, c := serve(t, h2, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/break":
				_, _ = io.WriteString(w, "half")
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			case "/early": // answers without the body
				w.WriteHeader(http.StatusForbidden)
			case "/away":
				w.Header().Set("Connection", "close") // HTTP/2: GOAWAY
			case "/to":
				http.Redirect(w, r, "/at", http.StatusTemporaryRedirect)
			case "/at":
				_, _ = io.Copy(w, r.Body)
			}
		})
		for round := range 5 {
			res, err := c.Get(srv.URL + "/break")
			if err == nil {
				_, err = io.ReadAll(res.Body)
				res.Body.Close()
			}
			if err == nil {
				t.Error("a broken answer was taken for a whole one")
			}
			if res, err = c.Post(srv.URL+"/early", "text/plain", bytes.NewReader(make([]byte, 5<<20))); err == nil {
				res.Body.Close()
				if res.StatusCode != http.StatusForbidden {
					t.Error(res.Status)
				}
			} else if h2 {
				t.Errorf("early: %v", err)
			}
			for range 3 {
				if res, err = c.Get(srv.URL + "/away"); err != nil {
					t.Fatalf("round %d: %v", round, err)
				}
				res.Body.Close()
			}
			if res, err = c.Post(srv.URL+"/to", "text/plain", strings.NewReader("again")); err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(b) != "again" {
				t.Errorf("after the redirect: %q", b)
			}
		}
	})
}

// What crypto/tls refuses is refused: who isn't trusted, another host's
// certificate, one that has run out, and TLS before 1.2.
func TestRefusals(t *testing.T) {
	srv, good := serve(t, true, func(http.ResponseWriter, *http.Request) {})
	get := func(change func(*tls.Config), to string) error {
		tr := &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: trusting(srv)}
		if change != nil {
			change(tr.TLSClientConfig)
		}
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		Use(tr, theSettings(t))
		defer tr.CloseIdleConnections()
		res, err := (&http.Client{Transport: tr}).Get(to)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	if res, err := good.Get(srv.URL); err != nil {
		t.Fatal(err)
	} else if res.Body.Close(); res.TLS == nil || res.TLS.Version != tls.VersionTLS13 || len(res.TLS.VerifiedChains) == 0 {
		t.Error("the answer doesn't say how it was protected")
	}
	if err := get(nil, "https://example.com/"); err != nil {
		t.Errorf("the certificate is for example.com too: %v", err)
	}
	var unknown x509.UnknownAuthorityError
	if err := get(func(c *tls.Config) { c.RootCAs = x509.NewCertPool() }, srv.URL); !errors.As(err, &unknown) {
		t.Errorf("not trusted: %v", err)
	}
	var host x509.HostnameError
	if err := get(nil, "https://other.test/"); !errors.As(err, &host) {
		t.Errorf("another host: %v", err)
	}
	var invalid x509.CertificateInvalidError
	if err := get(func(c *tls.Config) { c.Time = func() time.Time { return time.Now().AddDate(200, 0, 0) } }, srv.URL); !errors.As(err, &invalid) || invalid.Reason != x509.Expired {
		t.Errorf("run out: %v", err)
	}
	old := httptest.NewUnstartedServer(http.NotFoundHandler())
	old.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	old.Config.ErrorLog = log.New(io.Discard, "", 0)
	old.StartTLS()
	defer old.Close()
	tr := &http.Transport{TLSClientConfig: trusting(old)}
	Use(tr, theSettings(t))
	if _, err := (&http.Client{Transport: tr}).Get(old.URL); err == nil {
		t.Error("TLS 1.1 was taken")
	}
}

func TestHeaderLimit(t *testing.T) {
	each(t, func(t *testing.T, h2 bool) {
		srv, c := serve(t, h2, func(w http.ResponseWriter, r *http.Request) {
			n := 200 << 10
			if r.URL.Path == "/most" {
				n = 300 << 10
			}
			for i := range n / 1000 {
				w.Header().Set(fmt.Sprint("X-", i), strings.Repeat("x", 950))
			}
		})
		res, err := c.Get(srv.URL + "/much")
		if err != nil {
			t.Fatalf("200 KB: %v", err)
		}
		res.Body.Close()
		if res, err := c.Get(srv.URL + "/most"); err == nil {
			res.Body.Close()
			t.Error("300 KB of headers were taken")
		}
	})
}

func TestHandshakeTimeout(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0") // answers nothing
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	tr := &http.Transport{TLSHandshakeTimeout: 50 * time.Millisecond}
	Use(tr, theSettings(t))
	if _, err := (&http.Client{Transport: tr, Timeout: 20 * time.Second}).Get("https://" + l.Addr().String()); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

func TestProxy(t *testing.T) {
	srv, _ := serve(t, true, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "secret "+r.Proto) })
	var mu sync.Mutex
	var heads []string
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	go func() {
		for {
			c, err := proxy.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				var head strings.Builder
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					head.WriteString(line)
					if line == "\r\n" {
						break
					}
				}
				mu.Lock()
				heads = append(heads, head.String())
				mu.Unlock()
				if !strings.HasPrefix(head.String(), "CONNECT ") {
					_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nplain")
					return
				}
				to, err := net.Dial("tcp", srv.Listener.Addr().String())
				if err != nil {
					return
				}
				defer to.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
				go func() { _, _ = io.Copy(to, br) }()
				_, _ = io.Copy(c, to)
			}()
		}
	}()
	at, _ := url.Parse("http://" + proxy.Addr().String())
	tr := &http.Transport{Proxy: http.ProxyURL(at), ForceAttemptHTTP2: true, TLSClientConfig: trusting(srv)}
	Use(tr, theSettings(t))
	defer tr.CloseIdleConnections()
	for to, want := range map[string]string{"http://site.test/a": "plain", "https://example.com/": "secret HTTP/2.0"} {
		res, err := (&http.Client{Transport: tr}).Get(to)
		if err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != want {
			t.Errorf("%s: %q", to, b)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(heads, func(h string) bool {
		return strings.HasPrefix(h, "GET http://site.test/a HTTP/1.1\r\nHost: site.test\r\nProxy-Connection: keep-alive\r\n")
	}) {
		t.Errorf("the proxy got %q", heads)
	}
}

// frames is a server of its own that writes down what comes, over a
// connection without TLS, as net/http's own server hides it.
func TestFirstFrames(t *testing.T) {
	for _, table := range []uint32{4096, 0, 65536} {
		var dials atomic.Int32
		seen := make(chan struct{}, 4) // a request has come to the server
		here, there := net.Pipe()
		s := theSettings(t)
		tr := &http.Transport{DisableCompression: true, Protocols: new(http.Protocols), DialContext: func(context.Context, string, string) (net.Conn, error) {
			if dials.Add(1) > 1 {
				return nil, errors.New("a second connection")
			}
			return HTTP2(here, s), nil
		}}
		tr.Protocols.SetUnencryptedHTTP2(true)
		s.Configure(tr)
		c := &http.Client{Transport: tr}
		var got []string
		done := make(chan error, 1)
		go func() {
			done <- func() error {
				preface := make([]byte, len(http2.ClientPreface))
				if _, err := io.ReadFull(there, preface); err != nil || string(preface) != http2.ClientPreface {
					return fmt.Errorf("preface %q %v", preface, err)
				}
				out := make(chan func(*http2.Framer), 100)
				defer close(out)
				fr := http2.NewFramer(there, there)
				go func() {
					for fn := range out {
						fn(fr)
					}
				}()
				out <- func(fr *http2.Framer) {
					_ = fr.WriteSettings(http2.Setting{ID: http2.SettingHeaderTableSize, Val: table})
				}
				dec := hpack.NewDecoder(4096, nil)
				dec.SetAllowedMaxDynamicTableSize(max(table, 4096))
				for requests := 0; requests < 4; {
					f, err := fr.ReadFrame()
					if err != nil {
						return err
					}
					switch f := f.(type) {
					case *http2.SettingsFrame:
						if f.IsAck() {
							continue
						}
						line := "SETTINGS"
						_ = f.ForeachSetting(func(s http2.Setting) error {
							line += fmt.Sprintf(" %d=%d", s.ID, s.Val)
							return nil
						})
						got = append(got, line)
					case *http2.WindowUpdateFrame:
						if requests == 0 {
							got = append(got, fmt.Sprint("WINDOW ", f.StreamID, " ", f.Increment))
						}
					case *http2.HeadersFrame:
						requests++
						block := slices.Clone(f.HeaderBlockFragment())
						for ended := f.HeadersEnded(); !ended; {
							n, err := fr.ReadFrame()
							if err != nil {
								return err
							}
							cont, ok := n.(*http2.ContinuationFrame)
							if !ok {
								return fmt.Errorf("%v within a header block", n)
							}
							block, ended = append(block, cont.HeaderBlockFragment()...), cont.HeadersEnded()
						}
						hs, err := dec.DecodeFull(block)
						if err != nil {
							return err
						}
						line := fmt.Sprintf("HEADERS %d dep=%d ex=%v w=%d", f.StreamID, f.Priority.StreamDep, f.Priority.Exclusive, int(f.Priority.Weight)+1)
						for _, h := range hs {
							line += " " + h.Name
							if len(h.Value) < 40 {
								line += "=" + h.Value
							}
						}
						got = append(got, line)
						seen <- struct{}{}
						id := f.StreamID
						if requests == 2 { // the third request comes after the second has ended
							out <- func(fr *http2.Framer) {
								_ = fr.WriteHeaders(http2.HeadersFrameParam{StreamID: id, BlockFragment: []byte{0x88}, EndHeaders: true, EndStream: true})
							}
						}
					}
				}
				return nil
			}()
		}()
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan struct{})
		send := func(priority, long string) {
			r, _ := http.NewRequestWithContext(ctx, "GET", "http://site.test/p?q", nil)
			r.Header = http.Header{"User-Agent": {"G"}, "Accept": {"*/*"}, "Priority": {priority}, "Cookie": {"a=1; b=2"}, "Sec-Ch-Ua-Platform": {"P"}, "Sec-Ch-Ua": {"U"}, "Sec-Ch-Ua-Mobile": {"M"}, "Sec-Fetch-Mode": {"cors"}}
			if long != "" {
				r.Header.Set("X-Long", long)
			}
			res, err := c.Do(r)
			if err == nil {
				res.Body.Close()
			}
			if priority == "u=1, i" {
				close(first)
			}
		}
		arrived := func() { // with a connection that is still being opened, the next request opens another
			select {
			case <-seen:
			case <-time.After(10 * time.Second):
				t.Fatalf("table %d: a request did not come", table)
			}
		}
		go send("u=0, i", "")
		arrived()
		go send("u=1, i", "")
		arrived()
		<-first
		go send("i", strings.Repeat("long", 20000))
		arrived()
		go send("u=0", "")
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("table %d: %v", table, err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the server waits")
		}
		cancel()
		here.Close()
		there.Close()
		const rest = " :method=GET :authority=site.test :scheme=http :path=/p?q sec-ch-ua-platform=P"
		const end = " user-agent=G sec-ch-ua=U sec-ch-ua-mobile=M accept=*/* sec-fetch-mode=cors cookie=a=1 cookie=b=2 priority="
		want := []string{
			"SETTINGS 1=65536 2=0 4=6291456 6=262144",
			"WINDOW 0 15663105",
			"HEADERS 1 dep=0 ex=true w=256" + rest + end + "u=0, i",
			"HEADERS 3 dep=1 ex=true w=220" + rest + end + "u=1, i",
			"HEADERS 5 dep=1 ex=true w=147" + rest + strings.Replace(end, " sec-ch-ua=U", " x-long sec-ch-ua=U", 1) + "i",
			"HEADERS 7 dep=1 ex=true w=256" + rest + end + "u=0",
		}
		if !slices.Equal(got, want) {
			t.Errorf("table %d:\ngot  %s\nwant %s", table, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	}
}

// writes keeps what is written to a connection.
type writes struct {
	net.Conn
	bytes.Buffer
}

func (w *writes) Write(p []byte) (int, error) { return w.Buffer.Write(p) }
func (w *writes) Read(p []byte) (int, error)  { return w.Buffer.Read(p) }

// However the bytes are cut into writes, the same comes out.
func TestHTTP1InPieces(t *testing.T) {
	in := "GET /a HTTP/1.1\r\nHost: h\r\nUser-Agent: G\r\nAccept: */*\r\nSec-Ch-Ua: U\r\nSec-Fetch-Mode: cors\r\n\r\n" +
		"POST /b HTTP/1.1\r\nHost: h\r\nUser-Agent: G\r\nContent-Length: 10\r\nCookie: a=1\r\nAccept: x\r\n\r\nGET / HTTP" +
		"POST /c HTTP/1.1\r\nHost: h\r\nTransfer-Encoding: chunked\r\nX-Own: 1\r\n\r\n5\r\n\r\n\r\n\r\r\n0\r\n\r\n" +
		"PUT /d HTTP/1.1\r\nHost: h\r\nContent-Length: 0\r\nConnection: close\r\n\r\n" +
		"GET /ws HTTP/1.1\r\nHost: h\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nGET / HTTP/1.1\r\nZ: 1\r\nHost: x\r\n\r\n"
	want := "GET /a HTTP/1.1\r\nHost: h\r\nConnection: keep-alive\r\nUser-Agent: G\r\nsec-ch-ua: U\r\nAccept: */*\r\nSec-Fetch-Mode: cors\r\n\r\n" +
		"POST /b HTTP/1.1\r\nHost: h\r\nConnection: keep-alive\r\nContent-Length: 10\r\nUser-Agent: G\r\nAccept: x\r\nCookie: a=1\r\n\r\nGET / HTTP" +
		"POST /c HTTP/1.1\r\nHost: h\r\nConnection: keep-alive\r\nTransfer-Encoding: chunked\r\nX-Own: 1\r\n\r\n5\r\n\r\n\r\n\r\r\n0\r\n\r\n" +
		"PUT /d HTTP/1.1\r\nHost: h\r\nConnection: close\r\nContent-Length: 0\r\n\r\n" +
		"GET /ws HTTP/1.1\r\nHost: h\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nGET / HTTP/1.1\r\nZ: 1\r\nHost: x\r\n\r\n"
	for range 300 {
		w := &writes{}
		c := HTTP1(w, theSettings(t))
		for rest := in; rest != ""; {
			n := 1 + mrand.IntN(min(len(rest), 1+mrand.IntN(200)))
			if k, err := c.Write([]byte(rest[:n])); k != n || err != nil {
				t.Fatal(k, err)
			}
			rest = rest[n:]
		}
		if got := w.String(); got != want {
			t.Fatalf("got\n%s\nwant\n%s", got, want)
		}
	}
	w := &writes{}
	hello := "\x16\x03\x01\x02\x00GET / HTTP/1.1\r\nB: 1\r\n\r\n"
	if _, err := HTTP1(w, theSettings(t)).Write([]byte(hello)); err != nil || w.String() != hello {
		t.Errorf("TLS was changed: %q", w.String())
	}
}

// Go's decoder reads what the encoder writes, through changes of the table.
func TestEncoder(t *testing.T) {
	for range 200 {
		e := newEncoder()
		dec := hpack.NewDecoder(4096, nil)
		dec.SetAllowedMaxDynamicTableSize(maxTable)
		for range 40 {
			var b []byte
			if mrand.IntN(8) == 0 {
				n := []int{0, 50, 300, 4096, maxTable}[mrand.IntN(5)]
				e.resize(n)
				b = number(b, 0x20, 5, uint64(n))
			}
			var want []hpack.HeaderField
			for range mrand.IntN(12) {
				f := field{[]string{":path", ":authority", "cookie", "x-a", "x-b", "accept", "accept-encoding"}[mrand.IntN(7)],
					strings.Repeat(string(rune(mrand.IntN(256))), mrand.IntN(300)*mrand.IntN(2)) + fmt.Sprint(mrand.IntN(5))}
				b = e.add(b, f)
				want = append(want, hpack.HeaderField{Name: f.name, Value: f.value})
			}
			got, err := dec.DecodeFull(b)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%v\ngot  %v\nwant %v", err, got, want)
			}
		}
	}
}

func TestParseSettings(t *testing.T) {
	for _, bad := range []string{"", "ENABLE_PUSH=0", "INITIAL_WINDOW_SIZE=1", "X=1 INITIAL_WINDOW_SIZE=1 MAX_HEADER_LIST_SIZE=1", "INITIAL_WINDOW_SIZE=-1 MAX_HEADER_LIST_SIZE=1"} {
		if _, err := ParseSettings(bad, 1); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	for p, w := range []int{256, 220, 183, 147, 110, 74, 37, 1} {
		if weight(p) != w {
			t.Errorf("priority %d weighs %d, want %d", p, weight(p), w)
		}
	}
}

// BenchmarkSend compares with how net/http sends.
func BenchmarkSend(b *testing.B) {
	for _, h2 := range []bool{false, true} {
		for _, size := range []int{100, 8 << 20} {
			for _, own := range []bool{false, true} {
				b.Run(fmt.Sprintf("h2=%v/%d/chromium=%v", h2, size, own), func(b *testing.B) {
					body := make([]byte, size)
					srv, c := serve(b, h2, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
					if !own {
						tr := &http.Transport{ForceAttemptHTTP2: true, DisableCompression: true, TLSClientConfig: trusting(srv), MaxConnsPerHost: 6, MaxIdleConnsPerHost: 6}
						defer tr.CloseIdleConnections()
						c = &http.Client{Transport: tr}
					}
					b.SetBytes(int64(size))
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							r, _ := http.NewRequest("GET", srv.URL, nil)
							r.Header = http.Header{"User-Agent": {"G"}, "Accept": {"*/*"}, "Cookie": {"a=1; b=2"}, "Sec-Ch-Ua": {"U"}, "Priority": {"u=1, i"}}
							res, err := c.Do(r)
							if err != nil {
								b.Error(err)
								return
							}
							if n, err := io.Copy(io.Discard, res.Body); err != nil || n != int64(size) {
								b.Error(n, err)
							}
							res.Body.Close()
						}
					})
				})
			}
		}
	}
}

type letters struct{ n int64 } // n bytes that differ from place to place

func (l *letters) Read(p []byte) (int, error) {
	if l.n == 0 {
		return 0, io.EOF
	}
	k := int(min(int64(len(p)), l.n))
	for i := range p[:k] {
		x := l.n - int64(i)
		p[i] = byte(x ^ x>>8 ^ x>>16)
	}
	l.n -= int64(k)
	return k, nil
}

// More than the windows of a stream and of the connection, both ways at once,
// next to small requests.
func TestLarge(t *testing.T) {
	const size = 100 << 20
	sum := func(r io.Reader) string {
		h := sha256.New()
		n, err := io.Copy(h, r)
		return fmt.Sprintf("%d %v %x", n, err, h.Sum(nil))
	}
	want := sum(&letters{size})
	each(t, func(t *testing.T, h2 bool) {
		srv, c := serve(t, h2, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/down":
				_, _ = io.Copy(w, &letters{size})
			case "/up":
				_, _ = io.WriteString(w, sum(r.Body))
			}
		})
		var all sync.WaitGroup
		for i := range 4 {
			all.Go(func() {
				if i%2 == 0 {
					res, err := c.Get(srv.URL + "/down")
					if err != nil {
						t.Error(err)
						return
					}
					defer res.Body.Close()
					if got := sum(res.Body); got != want {
						t.Errorf("down: %s, want %s", got, want)
					}
					return
				}
				res, err := c.Post(srv.URL+"/up", "", &letters{size})
				if err != nil {
					t.Error(err)
					return
				}
				defer res.Body.Close()
				if got, _ := io.ReadAll(res.Body); string(got) != want {
					t.Errorf("up: %s, want %s", got, want)
				}
			})
		}
		for range 50 {
			res, err := c.Get(srv.URL + "/small")
			if err != nil {
				t.Error(err)
				break
			}
			_ = res.Body.Close()
		}
		all.Wait()
	})
}
