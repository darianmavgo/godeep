package fetch

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Names and passwords that a server asks for with 401 (net/http/http_auth_*.cc):
// Basic and Digest. Not here: NTLM and Negotiate, and those of proxies.

// SignIn is a server's question for a name and a password.
type SignIn struct {
	URL    *url.URL // what was asked for
	Origin string
	Realm  string
	Scheme string // "basic" or "digest"
	Page   bool   // it is for the page in the address bar
}

type signInKey struct{}

// WithSignIn has the requests made with ctx ask the person for a name and a
// password where a server wants them. ask waits for the answer; ok is false if they
// gave none.
func WithSignIn(ctx context.Context, ask func(context.Context, SignIn) (user, password string, ok bool)) context.Context {
	return context.WithValue(ctx, signInKey{}, ask)
}

// As in http_auth_cache.h.
const (
	mostRealms = 20
	mostPaths  = 10 // of a realm
)

// signedIn is what a realm got: it goes with the next requests to its paths.
type signedIn struct {
	origin         string
	c              challenge
	user, password string
	paths          []string // each ends in a slash
	count          int      // how often the nonce was used
}

type signIns struct {
	mu   sync.Mutex
	list []*signedIn // the last used at the end
}

// folder is GetParentDirectory: the path up to its last slash.
func folder(path string) string { return path[:strings.LastIndexByte(path, '/')+1] }

func pathOf(u *url.URL) string {
	if p := u.EscapedPath(); p != "" {
		return p
	}
	return "/"
}

func (s *signIns) use(e *signedIn) {
	s.list = append(slices.DeleteFunc(s.list, func(o *signedIn) bool { return o == e }), e)
}

// forPath is the header for a request to a place below one that wanted it.
func (s *signIns) forPath(method string, u *url.URL) (string, *signedIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *signedIn
	long, origin, at := 0, Origin(u), folder(pathOf(u))
	for _, e := range s.list {
		if e.origin != origin {
			continue
		}
		for _, p := range e.paths {
			if strings.HasPrefix(at, p) && len(p) > long {
				best, long = e, len(p)
			}
		}
	}
	if best == nil {
		return "", nil
	}
	s.use(best)
	return best.header(method, u), best
}

func (s *signIns) forRealm(origin string, c challenge) (user, password string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.list {
		if e.origin == origin && e.c.realm == c.realm && e.c.scheme == c.scheme {
			return e.user, e.password, true
		}
	}
	return "", "", false
}

// add keeps what is sent now, and gives the header for it.
func (s *signIns) add(method string, u *url.URL, c challenge, user, password string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	origin := Origin(u)
	i := slices.IndexFunc(s.list, func(e *signedIn) bool {
		return e.origin == origin && e.c.realm == c.realm && e.c.scheme == c.scheme
	})
	var e *signedIn
	if i >= 0 {
		e = s.list[i]
	} else {
		e = &signedIn{origin: origin}
	}
	e.c, e.user, e.password, e.count = c, user, password, 0
	at := folder(pathOf(u))
	if !slices.ContainsFunc(e.paths, func(p string) bool { return strings.HasPrefix(at, p) }) {
		e.paths = append(slices.DeleteFunc(e.paths, func(p string) bool { return strings.HasPrefix(p, at) }), at)
		e.paths = e.paths[max(0, len(e.paths)-mostPaths):]
	}
	s.use(e)
	s.list = s.list[max(0, len(s.list)-mostRealms):]
	return e.header(method, u)
}

// refused forgets a name and password that the server didn't take.
func (s *signIns) refused(origin string, c challenge, user, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = slices.DeleteFunc(s.list, func(e *signedIn) bool {
		return e.origin == origin && e.c.realm == c.realm && e.c.scheme == c.scheme && e.user == user && e.password == password
	})
}

// ForgetSignIns forgets the names and passwords that servers asked for.
func (f *Fetcher) ForgetSignIns() {
	f.signIns.mu.Lock()
	f.signIns.list = nil
	f.signIns.mu.Unlock()
}

// challenge is one of WWW-Authenticate.
type challenge struct {
	scheme, realm            string
	nonce, opaque, algorithm string
	qop, userhash, stale     bool
}

// challenges reads WWW-Authenticate, and returns the best that is known here.
func challenges(h http.Header) (best challenge, ok bool) {
	for _, line := range h.Values("Www-Authenticate") {
		for _, c := range splitChallenges(line) {
			got, fine := parseChallenge(c)
			if fine && (!ok || got.scheme == "digest" && best.scheme == "basic") {
				best, ok = got, true
			}
		}
	}
	return best, ok
}

// splitChallenges splits a header line where a word without "=" begins another
// scheme: Basic realm="a", Digest realm="b", nonce="c".
func splitChallenges(line string) (all []string) {
	for _, part := range splitOutside(line, ',') {
		part = strings.TrimSpace(part)
		word, _, _ := strings.Cut(part, " ")
		if part == "" {
			continue
		}
		if len(all) == 0 || !strings.Contains(word, "=") && !strings.HasPrefix(strings.TrimSpace(part[len(word):]), "=") {
			all = append(all, part)
		} else {
			all[len(all)-1] += "," + part
		}
	}
	return all
}

func parseChallenge(s string) (challenge, bool) {
	scheme, rest, _ := strings.Cut(s, " ")
	c := challenge{scheme: strings.ToLower(scheme)}
	if c.scheme != "basic" && c.scheme != "digest" {
		return c, false
	}
	for _, p := range splitOutside(rest, ',') {
		name, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		v = unquoted(strings.TrimSpace(v))
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "realm":
			c.realm = v
		case "nonce":
			c.nonce = v
		case "opaque":
			c.opaque = v
		case "stale":
			c.stale = strings.EqualFold(v, "true")
		case "userhash":
			c.userhash = strings.EqualFold(v, "true")
		case "algorithm":
			for _, a := range []string{"MD5", "MD5-sess", "SHA-256", "SHA-256-sess"} {
				if strings.EqualFold(v, a) {
					c.algorithm = a
				}
			}
			if c.algorithm == "" && c.scheme == "digest" {
				return c, false
			}
		case "qop":
			for _, q := range strings.Split(v, ",") {
				c.qop = c.qop || strings.EqualFold(strings.TrimSpace(q), "auth")
			}
		}
	}
	return c, c.scheme == "basic" || c.nonce != ""
}

func unquoted(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		if s[i] == '\\' && i+1 < len(s)-1 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// header is the value of Authorization. signIns.mu is held.
func (e *signedIn) header(method string, u *url.URL) string {
	if e.c.scheme == "basic" {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(e.user+":"+e.password))
	}
	e.count++
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	return e.c.digest(method, u.RequestURI(), e.user, e.password, hex.EncodeToString(b), e.count)
}

// digest is HttpAuthHandlerDigest::AssembleCredentials.
func (c challenge) digest(method, uri, user, password, cnonce string, count int) string {
	sum := func(s string) string {
		var h hash.Hash = md5.New()
		if strings.HasPrefix(c.algorithm, "SHA-256") {
			h = sha256.New()
		}
		_, _ = io.WriteString(h, s)
		return hex.EncodeToString(h.Sum(nil))
	}
	nc := fmt.Sprintf("%08x", count)
	a1 := sum(user + ":" + c.realm + ":" + password)
	if strings.HasSuffix(c.algorithm, "-sess") {
		a1 = sum(a1 + ":" + c.nonce + ":" + cnonce)
	}
	mid := ""
	if c.qop {
		mid = nc + ":" + cnonce + ":auth:"
	}
	response := sum(a1 + ":" + c.nonce + ":" + mid + sum(method+":"+uri))
	if c.userhash {
		user = sum(user + ":" + c.realm)
	}
	out := "Digest username=" + quoted(user) + ", realm=" + quoted(c.realm) + ", nonce=" + quoted(c.nonce) + ", uri=" + quoted(uri)
	if c.algorithm != "" {
		out += ", algorithm=" + c.algorithm
	}
	out += `, response="` + response + `"`
	if c.opaque != "" {
		out += ", opaque=" + quoted(c.opaque)
	}
	if c.qop {
		out += ", qop=auth, nc=" + nc + ", cnonce=" + quoted(cnonce)
	}
	if c.userhash {
		out += ", userhash=true"
	}
	return out
}

// mayAsk reports whether the person is asked for the sake of this request
// (blink's request_conversion.cc): not for a picture of another site, which could
// be there to get a password of this one.
func (m reqMeta) mayAsk(u, from *url.URL) bool {
	switch m.dest {
	case "image":
		return from == nil || Origin(from) == Origin(u)
	case "prefetch":
		return false
	}
	return !m.own && !m.forRule() && (m.navigation || u.User == nil)
}

// signingIn sends r by send, and again with a name and a password for as long as
// the server wants others and there are some. between is told of each answer but the
// last. It returns the last request too.
func (f *Fetcher) signingIn(r *http.Request, meta reqMeta, from *url.URL, send func(*http.Request) (*http.Response, error), between func(*http.Request, *http.Response)) (*http.Request, *http.Response, error) {
	var user, password string
	if u := r.URL.User; u != nil {
		user = u.Username()
		password, _ = u.Password()
		if name, pass, ok := r.BasicAuth(); ok && name == user && pass == password {
			r.Header.Del("Authorization") // net/http put it there, before anybody asked
		}
	}
	if meta.omitCredentials || meta.own || r.Header.Get("Authorization") != "" {
		resp, err := send(r)
		return r, resp, err
	}
	inURL := r.URL.User != nil && (meta.dest != "image" || meta.mayAsk(r.URL, from))
	header, e := f.signIns.forPath(r.Method, r.URL)
	var tried challenge
	sent := e != nil
	name, pass := "", ""
	if sent {
		r.Header.Set("Authorization", header)
		f.signIns.mu.Lock()
		tried, name, pass = e.c, e.user, e.password
		f.signIns.mu.Unlock()
	}
	origin := Origin(r.URL)
	for {
		resp, err := send(r)
		if err != nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			return r, resp, err
		}
		c, ok := challenges(resp.Header)
		if !ok {
			return r, resp, nil
		}
		same := sent && c.scheme == tried.scheme && c.realm == tried.realm
		if !same || !c.stale { // else only the nonce was too old
			if sent {
				f.signIns.refused(origin, tried, name, pass)
			}
			was, wasPass := name, pass
			if inURL {
				inURL, name, pass = false, user, password
			} else if name, pass, ok = f.signIns.forRealm(origin, c); !ok || same && name == was && pass == wasPass {
				if name, pass, ok = f.askSignIn(r, meta, from, c); !ok {
					return r, resp, nil
				}
			}
		}
		next, err := again(r)
		if err != nil {
			return r, resp, nil
		}
		between(r, resp)
		if resp.Body != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		}
		next.Header.Set("Authorization", f.signIns.add(r.Method, r.URL, c, name, pass))
		r, tried, sent = next, c, true
	}
}

// askSignIn asks the person, or takes what they said to another request meanwhile.
func (f *Fetcher) askSignIn(r *http.Request, meta reqMeta, from *url.URL, c challenge) (user, password string, ok bool) {
	if meta.held != nil {
		u := *r.URL
		u.User = nil
		for i := len(meta.held.by) - 1; i >= 0; i-- {
			by := &meta.held.by[i]
			user, password, ok, ask := by.h.SignIn(r.Context(), &by.now, SignIn{URL: &u, Origin: Origin(&u), Realm: c.realm, Scheme: c.scheme, Page: meta.isTopLevelNav})
			if !ask {
				return user, password, ok
			}
		}
	}
	ask, _ := r.Context().Value(signInKey{}).(func(context.Context, SignIn) (string, string, bool))
	if ask == nil || !meta.mayAsk(r.URL, from) {
		return "", "", false
	}
	u := *r.URL
	u.User = nil
	return ask(r.Context(), SignIn{URL: &u, Origin: Origin(&u), Realm: c.realm, Scheme: c.scheme, Page: meta.isTopLevelNav})
}
