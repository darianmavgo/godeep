package gomiumgio

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// The sign-in and security tests (docs/Testing.md, `godev check-signin`) run
// Gomium's window against web sites of their own: real servers on this
// computer's loopback, with real TLS and made-up accounts. Every name in .test
// leads to them. So do those in co.uk, for the rules about public suffixes, and
// www.youtube.com, which is on the list of package engagement.

// webSite is those servers. A handler is found by its host and path, or by
// its host alone.
type webSite struct {
	t        *testing.T
	secure   *httptest.Server
	plain    *httptest.Server
	roots    *x509.CertPool
	mu       sync.Mutex
	handlers map[string]http.HandlerFunc
	seen     []string // "GET https://app.test/path?query [cookies]"
}

func newWebSite(t *testing.T) *webSite {
	t.Helper()
	s := &webSite{t: t, handlers: map[string]http.HandlerFunc{}, roots: x509.NewCertPool()}
	ca, caKey := certificate(t, nil, nil, 24*time.Hour)
	s.roots.AddCert(ca)
	good, goodKey := certificate(t, ca, caKey, 24*time.Hour, "*.test", "*.app.test", "*.co.uk", "www.youtube.com")
	expired, expiredKey := certificate(t, ca, caKey, -time.Hour, "expired.test")
	unknown, unknownKey := certificate(t, nil, nil, 24*time.Hour, "unknown.test")
	pair := func(c *x509.Certificate, k *ecdsa.PrivateKey) *tls.Certificate {
		return &tls.Certificate{Certificate: [][]byte{c.Raw}, PrivateKey: k}
	}
	certs := map[string]*tls.Certificate{"": pair(good, goodKey), "expired.test": pair(expired, expiredKey),
		"unknown.test": pair(unknown, unknownKey)}
	other, otherKey := certificate(t, ca, caKey, 24*time.Hour, "someone-else.test")
	certs["wrong.test"] = pair(other, otherKey)
	quiet := log.New(io.Discard, "", 0) // refused certificates are part of the tests
	s.secure = httptest.NewUnstartedServer(s)
	s.secure.Config.ErrorLog = quiet
	s.secure.TLS = &tls.Config{GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if c := certs[h.ServerName]; c != nil {
			return c, nil
		}
		return certs[""], nil
	}}
	s.secure.StartTLS()
	s.plain = httptest.NewServer(s)
	t.Cleanup(s.secure.Close)
	t.Cleanup(s.plain.Close)
	return s
}

// certificate makes a certificate for names; with no names it is an authority,
// and with no parent it is signed by itself.
func certificate(t *testing.T, parent *x509.Certificate, parentKey *ecdsa.PrivateKey, left time.Duration, names ...string) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(1<<60))
	c := &x509.Certificate{
		SerialNumber: n, Subject: pkix.Name{CommonName: "godeep test " + strings.Join(names, " ")}, DNSNames: names,
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(left), BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if len(names) == 0 {
		c.IsCA, c.KeyUsage, c.ExtKeyUsage = true, x509.KeyUsageCertSign, nil
	}
	if parent == nil {
		parent, parentKey = c, k
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, &k.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	made, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return made, k
}

// at sets what answers at host/path or, without a path, everywhere at host.
func (s *webSite) at(where string, h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[where] = h
}

// page serves markup at where, with headers in pairs.
func (s *webSite) page(where, markup string, headers ...string) {
	s.at(where, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		for i := 0; i+1 < len(headers); i += 2 {
			if i == 0 || headers[i] != headers[i-2] {
				w.Header().Del(headers[i])
			}
			w.Header().Add(headers[i], headers[i+1])
		}
		_, _ = io.WriteString(w, markup)
	})
}

func (s *webSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	s.mu.Lock()
	h := s.handlers[r.Host+r.URL.Path]
	if h == nil && r.URL.Path == "/favicon.ico" { // the browser's own request: TestSiteIcon has those
		s.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	s.seen = append(s.seen, fmt.Sprintf("%s %s://%s%s [%s]", r.Method, scheme, r.Host, r.URL.RequestURI(), r.Header.Get("Cookie")))
	if h == nil {
		h = s.handlers[r.Host]
	}
	s.mu.Unlock()
	if h == nil {
		http.NotFound(w, r)
		return
	}
	h(w, r)
}

// asked is the requests that begin with prefix, as in seen.
func (s *webSite) asked(prefix string) (out []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.seen {
		if strings.HasPrefix(r, prefix) {
			out = append(out, r)
		}
	}
	return out
}

// transport leads every name to the site.
func (s *webSite) transport() *http.Transport {
	return &http.Transport{
		ForceAttemptHTTP2: true, DisableCompression: true,
		TLSClientConfig: &tls.Config{RootCAs: s.roots},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			to := s.plain
			switch _, port, _ := net.SplitHostPort(addr); port {
			case "443":
				to = s.secure
			case "80":
			default:
				return nil, errors.New("the site has no port " + port)
			}
			return (&net.Dialer{}).DialContext(ctx, network, to.Listener.Addr().String())
		},
	}
}

// profile is a new godeep.db to keep cookies in.
func (s *webSite) profile() *settings.Store {
	vol, err := hostdir.Open(s.t.TempDir())
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { vol.Close() })
	return settings.Open(vol)
}

// browser is a window on the site, and who sits in front of it.
type browser struct {
	t   *testing.T
	win *Window
	r   *rig
}

// loadsAgain has Back and Forward load a page again: a kept one has its scripts
// as they were (kept_test.go).
func (b *browser) loadsAgain() {
	f := b.win.ensureFetcher()
	f.SetMode(f.Mode().With("back_forward.pages", "0"))
}

// open starts Gomium with what st remembers.
func (s *webSite) open(t *testing.T, st *settings.Store, target string) *browser {
	t.Helper()
	opt := Options{Fetcher: s.fetcher(t), Store: st}
	return s.window(t, opt, target)
}

// fetcher finds the site.
func (s *webSite) fetcher(t *testing.T) *fetch.Fetcher {
	f := fetch.New()
	c := *f.Client
	tr := s.transport()
	c.Transport = tr
	f.Client = &c
	t.Cleanup(func() {
		tr.CloseIdleConnections()
		f.Close()
	})
	return f
}

func (s *webSite) window(t *testing.T, opt Options, target string) *browser {
	var closed bool
	local := localOptions(&closed)
	opt.Go, opt.Close = local.Go, local.Close
	b := &browser{t: t, win: New(theme(), opt, target), r: newRig(image.Pt(900, 700))}
	t.Cleanup(b.quit)
	return b
}

func (b *browser) quit() {
	if b.win != nil {
		b.win.Closed()
		b.win = nil
	}
}

func (b *browser) frame() {
	b.r.frame(16*time.Millisecond, b.win.Frame)
	time.Sleep(2 * time.Millisecond)
}

// wait lets the window run until ok, and reports whether that came in time.
func (b *browser) wait(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); ; {
		b.frame()
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// title waits until the tab shown has the title.
func (b *browser) title(want string) {
	b.t.Helper()
	if !b.wait(10*time.Second, func() bool { return b.win.tab().title() == want }) {
		w := b.win.tab()
		said := ""
		if p := w.web.page; p != nil {
			for _, c := range p.Console {
				said += "\n  " + c.Text
			}
			for _, e := range p.JSErrors {
				said += "\n  " + e.Error()
			}
		}
		b.t.Fatalf("no page %q after 10 s: at %s, %q, error %v, %d tabs%s", want, w.currentURL(), w.title(), w.err, len(b.win.tabs), said)
	}
}

// has waits for the element with the id to be on the page, laid out.
func (b *browser) has(id string) (x, y float32) {
	b.t.Helper()
	if !b.wait(10*time.Second, func() bool {
		w := b.win.tab()
		w.takeBack(-1)
		if w.loading || w.web.page == nil || w.web.box == nil {
			return false
		}
		bx, by, bw, bh, ok := w.web.page.Rect(w.web.page.Doc.ByID(id))
		if !ok {
			return false
		}
		v := b.win.view.Load()
		under := 0 // the bar for pop-ups
		if w.popups.text() != "" {
			under = int(downloadToastH)
		}
		x, y = float32(bx+bw/2), float32(by+bh/2)+float32(b.r.size.Y-under)-float32(v.h)
		return true
	}) {
		b.t.Fatalf("nothing to see of #%s at %s, %q", id, b.win.tab().currentURL(), b.win.tab().title())
	}
	return x, y
}

// click presses the element with the id.
func (b *browser) click(id string) {
	b.t.Helper()
	b.r.click(b.has(id))
	b.frame()
	b.frame()
}

// write types text into the field with the id.
func (b *browser) write(id, text string) {
	b.t.Helper()
	b.click(id)
	if !b.wait(5*time.Second, func() bool { return b.win.tab().web.typing() }) {
		b.t.Fatalf("#%s doesn't take the keys", id)
	}
	b.keys(text)
}

func (b *browser) keys(text string) {
	for _, c := range text {
		b.r.router.Queue(key.EditEvent{Text: string(c)})
		b.frame()
	}
}

func (b *browser) enter() {
	b.r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	b.frame()
}

// script serves code.
func script(code string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, code)
	}
}

func sha256Of(text string) string {
	sum := sha256.Sum256([]byte(text))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// A program may end once its window has closed: the last visit and its files are
// stored then.
func TestClosingStoresTheVisit(t *testing.T) {
	s := newWebSite(t)
	pr := s.profile()
	s.page("app.test/", `<!doctype html><title>Last</title><script src="/kept.js"></script>`)
	s.at("app.test/kept.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Cache-Control", "max-age=600")
		_, _ = w.Write([]byte("window.kept = 1"))
	})
	b := s.open(t, pr, "https://app.test/")
	b.title("Last")
	if !b.wait(10*time.Second, func() bool { return !b.win.Loading() }) { // a visit counts from then
		t.Fatal("the page goes on loading")
	}
	st := b.win.opt.Store
	b.quit()
	if h, err := st.WebHistoryList(t.Context(), 5); err != nil || len(h) != 1 || h[0].URL != "https://app.test/" {
		t.Errorf("the history has %+v, %v", h, err)
	}
	if n, err := st.Hash().Total(t.Context()); err != nil || n.Entries != 1 {
		t.Errorf("stored: %+v, %v", n, err)
	}
}
