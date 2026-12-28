package fetch

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/darianmavgo/gomium/web/wire"
)

// AltSvcEntry is a parsed RFC 7838 Alt-Svc advertisement.
type AltSvcEntry struct {
	Proto  string        // e.g. "h3", "h3-29"
	Host   string        // optional host override (empty = same host)
	Port   string        // e.g. "443"
	MaxAge time.Duration // default 24h when ma= is omitted
}

const (
	defaultAltSvcMaxAge = 24 * time.Hour
)

// ParseAltSvc parses an RFC 7838 Alt-Svc header value and returns any HTTP/3
// entries (protocol "h3") plus whether the server requested "clear".
func ParseAltSvc(header string) (entries []AltSvcEntry, clear bool) {
	s := strings.TrimSpace(header)
	if s == "" {
		return nil, false
	}
	if strings.EqualFold(s, "clear") {
		return nil, true
	}
	for _, part := range splitAltSvcMembers(s) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.EqualFold(part, "clear") {
			return nil, true
		}
		// Format: proto="host:port"; ma=2592000; persist=1
		semi := strings.IndexByte(part, ';')
		head := part
		params := ""
		if semi >= 0 {
			head = strings.TrimSpace(part[:semi])
			params = part[semi+1:]
		}
		eq := strings.IndexByte(head, '=')
		if eq <= 0 {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(head[:eq]))
		if proto != "h3" {
			continue
		}
		auth := strings.TrimSpace(head[eq+1:])
		if len(auth) < 2 || auth[0] != '"' || auth[len(auth)-1] != '"' {
			continue
		}
		auth = auth[1 : len(auth)-1]
		host, port, err := net.SplitHostPort(auth)
		if err != nil || port == "" {
			continue
		}
		ma := defaultAltSvcMaxAge
		for _, p := range strings.Split(params, ";") {
			pk, pv, ok := strings.Cut(strings.TrimSpace(p), "=")
			if !ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(pk), "ma") {
				if secs, err := strconv.Atoi(strings.TrimSpace(pv)); err == nil && secs >= 0 {
					ma = time.Duration(secs) * time.Second
				}
			}
		}
		entries = append(entries, AltSvcEntry{
			Proto:  proto,
			Host:   host,
			Port:   port,
			MaxAge: ma,
		})
	}
	return entries, false
}

// splitAltSvcMembers splits comma-separated Alt-Svc entries while respecting
// quoted authority strings.
func splitAltSvcMembers(s string) []string {
	var out []string
	start := 0
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case ',':
			if !inQuotes {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

type altSvcRecord struct {
	entry     AltSvcEntry
	expires   time.Time
	failUntil time.Time
	failed    int // how often, since it worked
}

type altSvcCache struct {
	mu      sync.RWMutex
	records map[string]altSvcRecord
	tell    atomic.Pointer[func()] // of KeepAlternatives
}

func newAltSvcCache() *altSvcCache {
	return &altSvcCache{records: make(map[string]altSvcRecord, 32)}
}

func (f *Fetcher) altSvcStore() *altSvcCache {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.altSvc == nil {
		f.altSvc = newAltSvcCache()
	}
	return f.altSvc
}

func (f *Fetcher) recordAltSvc(u *url.URL, hdr http.Header) {
	if f == nil || u == nil || hdr == nil || !strings.EqualFold(u.Scheme, "https") {
		return
	}
	vals := hdr.Values("Alt-Svc")
	if len(vals) == 0 {
		return
	}
	origin := strings.ToLower(u.Host)
	c := f.altSvcStore()
	now := f.now()
	for _, v := range vals {
		entries, clear := ParseAltSvc(v)
		if clear {
			c.mu.Lock()
			_, had := c.records[origin]
			delete(c.records, origin)
			c.mu.Unlock()
			if had {
				c.changed()
			}
			return
		}
		for _, e := range entries {
			if e.MaxAge <= 0 {
				continue
			}
			// Only upgrade same-host default-port H3 to avoid cross-host redirects.
			if e.Host != "" && !strings.EqualFold(e.Host, u.Hostname()) {
				continue
			}
			if e.Port != effectivePort(u) {
				continue
			}
			c.mu.Lock()
			rec := c.records[origin]
			// Most answers say it again: that is worth writing down when half of
			// the time is over, as in HttpServerProperties::SetAlternativeServicesInternal.
			news := rec.expires.Sub(now) < e.MaxAge/2 || rec.expires.Sub(now) > 2*e.MaxAge
			rec.entry = e
			rec.expires = now.Add(e.MaxAge)
			c.put(origin, rec)
			c.mu.Unlock()
			if news {
				c.changed()
			}
			return
		}
	}
}

func (f *Fetcher) shouldTryH3(r *http.Request) bool {
	if f == nil || r == nil || r.URL == nil || !strings.EqualFold(r.URL.Scheme, "https") || !f.Mode().Bool("http3.allowed") {
		return false
	}
	// Never try H3 on loopback or raw IP test endpoints.
	host := r.URL.Hostname()
	if host == "" || host == "localhost" || net.ParseIP(host) != nil {
		return false
	}
	// Only upgrade idempotent requests or requests whose body can be replayed
	// if QUIC fails and we fall back to HTTP/2.
	if r.Body != nil && r.GetBody == nil {
		return false
	}
	f.clientMu.Lock()
	c := f.altSvc
	f.clientMu.Unlock()
	if c == nil {
		return false
	}
	now := f.now()
	origin := strings.ToLower(r.URL.Host)
	c.mu.RLock()
	rec, ok := c.records[origin]
	c.mu.RUnlock()
	if !ok || now.After(rec.expires) || now.Before(rec.failUntil) {
		return false
	}
	return true
}

func (f *Fetcher) markH3Failed(u *url.URL) {
	if f == nil || u == nil {
		return
	}
	c := f.altSvcStore()
	origin := strings.ToLower(u.Host)
	now := f.now()
	c.mu.Lock()
	rec := c.records[origin]
	rec.failUntil = now.Add(min(time.Duration(f.Mode().Int("http3.broken_seconds"))*time.Second<<min(rec.failed, 10), 48*time.Hour))
	rec.failed++
	c.put(origin, rec)
	c.mu.Unlock()
	c.changed()
}

// h3Worked has the next failure count as the first.
func (f *Fetcher) h3Worked(u *url.URL) {
	c := f.altSvcStore()
	origin := strings.ToLower(u.Host)
	c.mu.Lock()
	rec, ok := c.records[origin]
	again := ok && rec.failed > 0
	if again {
		rec.failed = 0
		c.records[origin] = rec
	}
	c.mu.Unlock()
	if again {
		c.changed()
	}
}

func (f *Fetcher) http3Transport() http.RoundTripper {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.h3RT != nil {
		return f.h3RT
	}
	t := &http3.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			Time:       f.Now,
		},
		QUICConfig:         quicConfig(f.Mode()),
		DisableCompression: true,
		Dial: func(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
			return f.openQUIC(ctx, addr, tc, qc, false)
		},
	}
	if m := f.Mode(); m.Get("connection.sender") == "chromium" {
		t.MaxResponseHeaderBytes = m.Int("http3.max_header_list")
		t.Style = http3.Style{
			TableRoom: uint64(m.Int("http3.table_bytes")), TableStreams: uint64(m.Int("http3.table_streams")),
			Reserved: m.Bool("http3.reserved"), Priorities: m.Bool("http3.priority_frames"),
		}
		t.EnableDatagrams, t.QUICConfig.EnableDatagrams = true, true
		if s, err := wire.Of(m); err == nil {
			f.keepSessions(&s)
			t.Arrange = s.Arrange3
			if over := s.OverQUIC; over != nil {
				f.h3TLS = func(where string) func(*tls.QUICConfig) quic.TLSConn {
					fn := over(where)
					if fn == nil {
						return nil
					}
					return func(cfg *tls.QUICConfig) quic.TLSConn { return fn(cfg) }
				}
			}
		}
	}
	f.h3RT = t
	return f.h3RT
}
