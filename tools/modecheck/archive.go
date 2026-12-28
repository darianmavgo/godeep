package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
)

// A saved site is a folder with what its servers sent once, those of other
// sites included: index.jsonl has a line for each answer, and names the file
// with its body. It is answered under its own addresses, on this computer
// alone: both browsers are told that every host is here.
type archive struct {
	dir   string
	start string
	recs  map[string]*archived
	loose map[string]*archived // by the address without its query, which often has the time or chance in it
	at    string
	asked func()
}

type archived struct {
	Method, URL string
	Status      int
	Header      http.Header
	Body        string
}

func loosely(method, address string) string {
	address, _, _ = strings.Cut(address, "?")
	return method + " " + address
}

// archiveIn is the folder with the answers in dir, or "" if dir isn't a saved site.
func archiveIn(dir string) string {
	for _, d := range []string{dir, filepath.Join(dir, "arch")} {
		if _, err := os.Stat(filepath.Join(d, "index.jsonl")); err == nil {
			return d
		}
	}
	return ""
}

func readArchive(dir string) (*archive, error) {
	b, err := os.ReadFile(filepath.Join(dir, "index.jsonl"))
	if err != nil {
		return nil, err
	}
	a := &archive{dir: dir, recs: map[string]*archived{}, loose: map[string]*archived{}}
	for i, l := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		r := &archived{}
		if err := json.Unmarshal(l, r); err != nil {
			return nil, fmt.Errorf("%s, line %d: %w", dir, i+1, err)
		}
		if u, err := url.Parse(r.URL); err == nil { // as it is asked for
			r.URL = fetch.Canonical(u).String()
		}
		if a.start == "" {
			a.start = r.URL
		}
		a.recs[r.Method+" "+r.URL] = r
		a.loose[loosely(r.Method, r.URL)] = r
	}
	return a, nil
}

func (a *archive) find(method, address string) *archived {
	if r := a.recs[method+" "+address]; r != nil {
		return r
	}
	return a.loose[loosely(method, address)]
}

func (a *archive) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	a.asked()
	defer a.asked()
	u := url.URL{Scheme: "http", Host: q.Host, Path: q.URL.Path, RawPath: q.URL.RawPath, RawQuery: q.URL.RawQuery}
	if q.TLS != nil {
		u.Scheme = "https"
	}
	r := a.find(q.Method, u.String())
	if r == nil || q.Header.Get("Upgrade") != "" {
		w.WriteHeader(http.StatusGatewayTimeout) // the same for both
		return
	}
	body, err := os.ReadFile(filepath.Join(a.dir, filepath.Base(r.Body)))
	if err != nil {
		w.WriteHeader(http.StatusGatewayTimeout)
		return
	}
	for k, v := range r.Header {
		switch k {
		case "Content-Length", "Connection", "Keep-Alive", "Transfer-Encoding", "Alt-Svc", "Strict-Transport-Security":
		default:
			w.Header()[k] = v
		}
	}
	if o := q.Header.Get("Origin"); o != "" { // it was saved for one of the site's origins
		if was := w.Header().Get("Access-Control-Allow-Origin"); was != "" && was != "*" {
			w.Header().Set("Access-Control-Allow-Origin", o)
		}
	}
	w.WriteHeader(r.Status)
	_, _ = w.Write(body)
}

// serve answers for every host, with TLS and without, at one port.
func (a *archive) serve() (stop func(), err error) {
	ca, err := theCert()
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	a.at = l.Addr().String()
	var mu sync.Mutex
	certs := map[string]*tls.Certificate{}
	conf := &tls.Config{NextProtos: []string{"h2", "http/1.1"}, GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		if c := certs[h.ServerName]; c != nil {
			return c, nil
		}
		// With the key of theCert, by which Chrome trusts it.
		tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "modecheck of a saved site"}, DNSNames: []string{h.ServerName},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, tpl, ca.Leaf, ca.Leaf.PublicKey, ca.PrivateKey)
		if err != nil {
			return nil, err
		}
		c := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: ca.PrivateKey}
		certs[h.ServerName] = c
		return c, nil
	}}
	quiet := log.New(io.Discard, "", 0)
	secure, plain := &conns{from: l, ch: make(chan net.Conn)}, &conns{from: l, ch: make(chan net.Conn)}
	servers := []*http.Server{{Handler: a, ErrorLog: quiet, TLSConfig: conf}, {Handler: a, ErrorLog: quiet}}
	done := make(chan struct{})
	secure.done, plain.done = done, done
	go func() { _ = servers[0].ServeTLS(secure, "", "") }()
	go func() { _ = servers[1].Serve(plain) }()
	go accept2(l, done, secure.ch, plain.ch)
	return func() {
		close(done)
		l.Close()
		for _, s := range servers {
			s.Close()
		}
	}, nil
}

// accept2 tells connections with TLS from those without by their first byte.
func accept2(l net.Listener, done chan struct{}, secure, plain chan net.Conn) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			r := bufio.NewReader(c)
			first, err := r.Peek(1)
			if err != nil {
				c.Close()
				return
			}
			to := plain
			if first[0] == 22 { // a TLS handshake
				to = secure
			}
			select {
			case to <- peeked{c, r}:
			case <-done:
				c.Close()
			}
		}()
	}
}

type conns struct {
	from net.Listener
	ch   chan net.Conn
	done chan struct{}
}

func (l *conns) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *conns) Close() error   { return nil }
func (l *conns) Addr() net.Addr { return l.from.Addr() }

// dial connects Gomium to the archive, whatever host it wants.
func (a *archive) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp4", a.at)
}

var (
	anAddress = regexp.MustCompile(`(https?|wss?|blob|data):[^\s'")]+|[\w.-]+\.(com|org|net|io|dev|tv|gov)/[^\s'")]*`)
	aNumber   = regexp.MustCompile(`[0-9]+`)
	anID      = regexp.MustCompile(`\b[0-9a-f-]{16,}\b`)
)

// general takes out of a difference what is of one site alone.
func general(d difference) (what, chrome, ours string) {
	short := func(s string) string {
		s = aNumber.ReplaceAllString(anID.ReplaceAllString(anAddress.ReplaceAllString(s, "ADDRESS"), "ID"), "N")
		if len(s) > 300 {
			s = s[:300]
		}
		return s
	}
	what = d.what
	switch kind, _, _ := strings.Cut(d.what, ","); {
	case strings.HasPrefix(d.what, "order of "):
		return d.what, "", ""
	case kind == "console", kind == "event", kind == "storage", kind == "script", kind == "cookie", kind == "cookie sent":
		what += " " + short(d.where)
	}
	return what, short(d.chrome), short(d.ours)
}

// bySites lists the differences by how many sites have them.
func bySites(w io.Writer, names []string, ds [][]difference) {
	type same struct{ what, chrome, ours string }
	type found struct {
		same
		sites   []string
		times   int
		example string
	}
	all := map[same]*found{}
	var order []*found
	for i, l := range ds {
		for _, d := range l {
			var s same
			s.what, s.chrome, s.ours = general(d)
			f := all[s]
			if f == nil {
				f = &found{same: s, example: names[i] + ": " + d.where}
				all[s], order = f, append(order, f)
			}
			f.times++
			if n := len(f.sites); n == 0 || f.sites[n-1] != names[i] {
				f.sites = append(f.sites, names[i])
			}
		}
	}
	sortFound(order, func(f *found) (int, int, string) { return len(f.sites), f.times, f.what })
	fmt.Fprintf(w, "\n%d differences, by the number of sites that have them:\n", len(order))
	for _, f := range order {
		fmt.Fprintf(w, "%d sites, %d times: %s\n      Chromium  %s\n      Gomium    %s\n      e.g. %.300s\n      on %s\n", len(f.sites), f.times, f.what, f.chrome, f.ours, f.example, strings.Join(f.sites, " "))
	}
}

func sortFound[T any](l []T, by func(T) (int, int, string)) {
	slices.SortStableFunc(l, func(a, b T) int {
		as, at, aw := by(a)
		bs, bt, bw := by(b)
		return cmp.Or(cmp.Compare(bs, as), cmp.Compare(bt, at), cmp.Compare(aw, bw))
	})
}
