package fetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
)

// Local network access, after Chromium's services/network
// (local_network_access_checker.cc, ip_address_space_util.cc): what a page of
// a public address asks for may not come from this machine or the network it
// is in, unless the person allows it (WithAsk). The connection's
// address decides, so names and redirects that lead there are no way around,
// and it is known before anything is sent. Not held to it: main-frame
// navigations, pages that are local themselves, a secure page's own origin,
// and what goes through a proxy, whose address says nothing.

// localPrefixes are the addresses that aren't public. The first match counts.
var localPrefixes = func() (list []struct {
	p    netip.Prefix
	name string
}) {
	for _, s := range []string{
		"127.0.0.0/8 loopback", "10.0.0.0/8 local", "172.16.0.0/12 local", "192.168.0.0/16 local",
		"169.254.0.0/16 local", "0.0.0.0/32 loopback", "0.0.0.0/8 local", "100.64.0.0/10 local",
		"::1/128 loopback", "fc00::/7 local", "fe80::/10 local", "::/128 loopback",
		"2001:db8::/32 local", "3fff::/20 local", "fec0::/10 local",
	} {
		p, name, _ := strings.Cut(s, " ")
		list = append(list, struct {
			p    netip.Prefix
			name string
		}{netip.MustParsePrefix(p), name})
	}
	return list
}()

// addressSpace is "loopback" or "local" for an address of this machine or its
// network, and "" for a public one.
func addressSpace(a netip.Addr) string {
	a = a.Unmap().WithZone("")
	for _, l := range localPrefixes {
		if l.p.Contains(a) {
			return l.name
		}
	}
	return ""
}

// HostSpace is the address space of host as far as its name says: loopback or local,
// or "" for public.
func HostSpace(host string) string { return hostSpace(host) }

// hostSpace is addressSpace for a host that says it by itself: an address, or
// localhost.
func hostSpace(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "loopback"
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return addressSpace(a)
	}
	return ""
}

func remoteSpace(c net.Conn) string {
	if c.RemoteAddr() == nil {
		return ""
	}
	if at, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil {
		return addressSpace(at.Addr())
	}
	return ""
}

// ErrLocalNetwork is that a public page asked for something local.
var ErrLocalNetwork = errors.New("net::ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS")

func refusedLocal(space string) error { return localNetworkError{space} }

type localNetworkError struct{ space string }

func (e localNetworkError) Error() string {
	return ErrCORS.Error() + ": Permission was denied for this request to access the `" + e.space + "` address space."
}

func (e localNetworkError) Unwrap() error        { return ErrCORS } // as which Chromium reports it
func (e localNetworkError) Is(target error) bool { return target == ErrLocalNetwork }

// Browser stands for the document of an empty page that the browser itself has opened. No
// page can run anything there, only the developer tools: like Chromium, it counts as one
// of this machine.
var Browser = &url.URL{Scheme: "about", Opaque: "blank"}

type clientKey struct{}

// WithClient says which document the requests made with ctx are for: its
// address, or nil for one that has none of its own, which counts as public.
func WithClient(ctx context.Context, document *url.URL) context.Context {
	return context.WithValue(ctx, clientKey{}, document)
}

type askKey struct{}

// WithAsk says how to ask whether the document may get at a space: "local",
// the network, or "loopback", this machine. ask waits for the answer; nil asks
// nobody and refuses.
func WithAsk(ctx context.Context, ask func(ctx context.Context, space string) bool) context.Context {
	return context.WithValue(ctx, askKey{}, ask)
}

// allowed asks for a request that is held back. Only a secure page may ask.
func allowed(ctx context.Context, space string) bool {
	client, _ := clientOf(ctx)
	ask, _ := ctx.Value(askKey{}).(func(context.Context, string) bool)
	return ask != nil && client != nil && Trustworthy(client) && ask(ctx, space)
}

// hosts is what is known of the hosts that answered in this run.
type hosts struct {
	mu      sync.Mutex
	local   map[string]string // the space of those that have a local address
	public  map[string]bool   // those that have had a public one, or a proxy's
	proxies map[string]bool   // host:port
}

func (h *hosts) add(host, space string) {
	host = strings.ToLower(host)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.local == nil {
		h.local, h.public = map[string]string{}, map[string]bool{}
	}
	if space == "" {
		h.public[host] = true
	} else {
		h.local[host] = space
	}
}

func (h *hosts) addProxy(u *url.URL) {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
	}
	if port == "" {
		port = "80"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.proxies == nil {
		h.proxies = map[string]bool{}
	}
	h.proxies[strings.ToLower(net.JoinHostPort(u.Hostname(), port))] = true
}

func (h *hosts) isProxy(addr string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.proxies[strings.ToLower(addr)]
}

func (h *hosts) localSpace(host string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.local[strings.ToLower(host)]
}

// spaceOf is the space that host's answers came from, "" for the public one.
func (h *hosts) spaceOf(host string) string {
	if space := hostSpace(host); space != "" {
		return space
	}
	if h.isLocal(host) {
		return h.localSpace(host)
	}
	return ""
}

// isLocal reports whether documents of host are local ones. A host that has
// had a public address stays public: its name could be pointed anywhere.
func (h *hosts) isLocal(host string) bool {
	if hostSpace(host) != "" {
		return true
	}
	host = strings.ToLower(host)
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.local[host] != "" && !h.public[host]
}

// clientOf is the document that a request with ctx is for, if any: nil for one
// that has no address.
func clientOf(ctx context.Context) (client *url.URL, known bool) {
	if client, known = ctx.Value(clientKey{}).(*url.URL); known {
		return client, true
	}
	meta, _ := ctx.Value(reqMetaKey{}).(reqMeta)
	from := meta.initiatorOrigin
	if from == "" {
		from = meta.referrer
	}
	if from == "" {
		return nil, false
	}
	client, _ = url.Parse(from)
	return client, true
}

// heldBack reports whether a request made with ctx for u may only go to
// public addresses.
func (f *Fetcher) heldBack(ctx context.Context, u *url.URL) bool {
	meta, _ := ctx.Value(reqMetaKey{}).(reqMeta)
	if meta.navigation {
		return false
	}
	client, known := clientOf(ctx)
	if !known {
		return false // no page asks
	}
	switch client {
	case nil:
		return true
	case Browser:
		return false
	}
	switch client.Scheme {
	case "file", "godeep", "chrome": // a file of the person's, or a page of the browser's own
		return false
	case "http", "https":
		return !f.hosts.isLocal(client.Hostname()) && !(SameOrigin(client, u) && Trustworthy(u))
	}
	return true
}

// errLocalAddress is that a connection for public addresses got a local one.
type errLocalAddress struct{ space string }

func (e *errLocalAddress) Error() string { return "fetch: the address is " + e.space }

// publicOnly is dial for connections that anyone's requests may share: it
// gives up those that lead to a local address, before anything is sent.
func (f *Fetcher) publicOnly(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil || f.hosts.isProxy(addr) {
			return conn, err
		}
		if space := remoteSpace(conn); space != "" {
			_ = conn.Close()
			return nil, &errLocalAddress{space}
		}
		return conn, nil
	}
}

// only is dial for what the person allowed: addresses in that space. A name
// may lead elsewhere by the time it is dialed.
func (f *Fetcher) only(space string, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil || f.hosts.isProxy(addr) {
			return conn, err
		}
		if at := remoteSpace(conn); at != "" && at != space {
			_ = conn.Close()
			return nil, &errLocalAddress{at}
		}
		return conn, nil
	}
}

// Dialer is the dial function for a connection of the page that ctx is for
// (WithClient), such as a WebSocket's to u.
func (f *Fetcher) Dialer(ctx context.Context, u *url.URL) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dial := dialFunc((&net.Dialer{}).DialContext)
	if f.Dial != nil {
		dial = f.Dial
	}
	at := *u
	at.Scheme = strings.Replace(at.Scheme, "ws", "http", 1)
	if !f.heldBack(ctx, &at) {
		return dial
	}
	public := f.publicOnly(dial)
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if space := hostSpace(at.Hostname()); space != "" {
			if allowed(ctx, space) {
				return f.only(space, dial)(ctx, network, addr)
			}
			return nil, refusedLocal(space)
		}
		conn, err := public(ctx, network, addr)
		if e := (*errLocalAddress)(nil); errors.As(err, &e) {
			if allowed(ctx, e.space) {
				return f.only(e.space, dial)(ctx, network, addr)
			}
			return nil, refusedLocal(e.space)
		}
		return conn, err
	}
}

// noting is dial for the connections that may go anywhere. A host that had a
// public address once isn't local from then on.
func (f *Fetcher) noting(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err == nil && remoteSpace(conn) == "" {
			if host, _, err := net.SplitHostPort(addr); err == nil {
				f.hosts.add(host, "")
			}
		}
		return conn, err
	}
}

// spaced sends requests over connections to public addresses, and those that
// may go to local ones over others.
type spaced struct {
	f           *Fetcher
	public, any http.RoundTripper
	asked       map[string]http.RoundTripper // by the space that was allowed
}

func (s spaced) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Hostname()
	held := s.f.heldBack(r.Context(), r.URL)
	space := hostSpace(host)
	if held && space == "" && s.f.hosts.isProxy(net.JoinHostPort(host, effectivePort(r.URL))) {
		space = "local"
	}
	if held && space != "" {
		if !allowed(r.Context(), space) {
			return nil, refusedLocal(space)
		}
		return s.allowed(r, space)
	}
	if !held {
		if space == "" {
			space = s.f.hosts.localSpace(host)
		}
		if space != "" {
			return s.anywhere(r, space)
		}
	}
	first, once := again(r)
	if once != nil { // its body is there only once
		if !held {
			return s.any.RoundTrip(r)
		}
		first = r
	}
	resp, err := s.public.RoundTrip(first)
	if err == nil {
		s.f.hosts.add(host, "")
		return resp, nil
	}
	if e := (*errLocalAddress)(nil); errors.As(err, &e) {
		if held && (once != nil || !allowed(r.Context(), e.space)) {
			return nil, refusedLocal(e.space)
		}
		if held {
			return s.allowed(r, e.space)
		}
		return s.anywhere(r, e.space)
	}
	return nil, err
}

// allowed sends r, which the person allowed to get at space.
func (s spaced) allowed(r *http.Request, space string) (*http.Response, error) {
	resp, err := s.asked[space].RoundTrip(r)
	if e := (*errLocalAddress)(nil); errors.As(err, &e) {
		return nil, refusedLocal(e.space)
	}
	return resp, err
}

// anywhere sends r to a host that was local; noting finds out if it isn't any
// more.
func (s spaced) anywhere(r *http.Request, space string) (*http.Response, error) {
	resp, err := s.any.RoundTrip(r)
	if err == nil && hostSpace(r.URL.Hostname()) == "" {
		s.f.hosts.add(r.URL.Hostname(), space)
	}
	return resp, err
}
