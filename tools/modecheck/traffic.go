package main

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"godeep/tools/wiretap"
)

// compareTraffic tells where the traffic of Gomium isn't that of Chromium on
// the same pages: connections, then requests.
func compareTraffic(chromium, ours *wiretap.Traffic) string {
	var b strings.Builder
	n := 0
	differ := func(what, c, g string) {
		if c != g {
			n++
			fmt.Fprintf(&b, "  ≠ %s\n      Chromium  %s\n      Gomium    %s\n", what, orNone(c), orNone(g))
		}
	}
	c, g := ownRequests(chromium), ownRequests(ours)
	fmt.Fprintf(&b, "Connections: Chromium %d, Gomium %d. Requests: Chromium %d, Gomium %d.\n", len(chromium.Conns), len(ours.Conns), len(c), len(g))
	for _, secure := range []string{"h2", "http/1.1"} {
		lc, lg := firstLink(chromium, secure), firstLink(ours, secure)
		if lc == nil || lg == nil {
			continue
		}
		fmt.Fprintf(&b, "\nHow a connection for %s starts\n", secure)
		differ("TLS version", lc.Version, lg.Version)
		differ("cipher chosen", lc.Cipher, lg.Cipher)
		hc, err1 := parseHello(lc.Hello)
		hg, err2 := parseHello(lg.Hello)
		if err1 == nil && err2 == nil {
			fc, fg := hc.Facts(), hg.Facts()
			for _, k := range []string{"version", "session_id_length", "ciphers", "extensions", "groups", "key_shares", "signature_algorithms", "supported_versions", "alpn", "certificate_compression"} {
				differ("ClientHello "+k, fc[k], fg[k])
			}
		}
		differ("first HTTP/2 frames", strings.Join(lc.Start, " | "), strings.Join(lg.Start, " | "))
	}

	pairs, onlyC, onlyG := pairUp(c, g)
	if order := func(l []*wiretap.Exchange) string {
		var s []string
		for _, e := range l {
			s = append(s, e.Method+" "+plainURL(e.URL))
		}
		return strings.Join(s, "\n                ")
	}; len(pairs) > 0 {
		var oc, og []*wiretap.Exchange
		for _, p := range pairs {
			oc = append(oc, p[0])
		}
		for _, e := range g {
			if slices.ContainsFunc(pairs, func(p [2]*wiretap.Exchange) bool { return p[1] == e }) {
				og = append(og, e)
			}
		}
		if a, z := order(oc), order(og); a != z {
			b.WriteString("\nOrder of the requests that both send\n")
			differ("order", a, z)
		}
	}
	kc, kg := given(chromium), given(ours)
	type kind struct{ what, c, g string }
	var kinds []kind
	where := map[kind][]string{} // the same difference in many requests is told once
	orders := map[string]bool{}  // of headers, in Gomium
	for _, p := range pairs {
		e, f := p[0], p[1]
		differ := func(what, c, g string) {
			if c == g {
				return
			}
			k := kind{what, c, g}
			if what == headerOrder {
				orders[g] = true
				k = kind{what, "", ""}
			}
			if where[k] == nil {
				kinds = append(kinds, k)
			}
			where[k] = append(where[k], e.Method+" "+plainURL(e.URL))
		}
		differ("protocol", e.Proto, f.Proto)
		differ("status", strconv.Itoa(e.Status), strconv.Itoa(f.Status))
		differ("redirect", wiretap.Get(e.Answer, "location"), wiretap.Get(f.Answer, "location"))
		differ("cookies set", cookiesSet(e), cookiesSet(f))
		differ("cookies sent", cookiesSent(e, kc), cookiesSent(f, kg))
		differ("body", body(e, kc), body(f, kg))
		nc, ng := headerNames(e), headerNames(f)
		sc, sg := slices.Sorted(slices.Values(nc)), slices.Sorted(slices.Values(ng))
		differ("headers only one has", strings.Join(without(sc, sg), " "), strings.Join(without(sg, sc), " "))
		differ(headerOrder, strings.Join(without(nc, without(sc, sg)), " "), strings.Join(without(ng, without(sg, sc)), " "))
		for _, k := range slices.Compact(sc) {
			if slices.Contains(sg, k) && !strings.EqualFold(k, "cookie") && !strings.EqualFold(k, "content-length") {
				differ("header "+k, headless.ReplaceAllString(wiretap.Get(e.Headers, k), "Chrome/"), wiretap.Get(f.Headers, k))
			}
		}
		tc, err1 := e.Text()
		tg, err2 := f.Text()
		if err1 == nil && err2 == nil {
			differ("answer's length, uncompressed", strconv.Itoa(len(tc)), strconv.Itoa(len(tg)))
		}
	}
	b.WriteString("\nRequests that both send\n")
	for _, k := range kinds {
		if k.what == headerOrder {
			n++
			fmt.Fprintf(&b, "  ≠ %s: Gomium has %d orders, none of them Chromium's\n", k.what, len(orders))
			for _, p := range pairs {
				if p[0].Method+" "+plainURL(p[0].URL) == where[k][0] {
					fmt.Fprintf(&b, "      Chromium  %s\n      Gomium    %s\n", strings.Join(headerNames(p[0]), " "), strings.Join(headerNames(p[1]), " "))
					break
				}
			}
		} else {
			differ(k.what, k.c, k.g)
		}
		at := where[k]
		fmt.Fprintf(&b, "      in %d of %d: %s\n", len(at), len(pairs), strings.Join(at[:min(3, len(at))], ", "))
	}
	list := func(who string, l []*wiretap.Exchange) {
		if len(l) > 0 {
			fmt.Fprintf(&b, "\nOnly %s sends\n", who)
			for _, e := range l {
				n++
				fmt.Fprintf(&b, "  ≠ %s %s (%d)\n", e.Method, plainURL(e.URL), e.Status)
			}
		}
	}
	list("Chromium", onlyC)
	list("Gomium", onlyG)
	fmt.Fprintf(&b, "\n%d requests in both; %d kinds of differences.\n", len(pairs), n)
	return b.String()
}

const headerOrder = "order of the headers"

func headerNames(e *wiretap.Exchange) (out []string) {
	for _, h := range e.Headers {
		if out == nil || out[len(out)-1] != h.Name { // HTTP/2 splits cookies
			out = append(out, h.Name)
		}
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func without(l, those []string) (out []string) {
	for _, v := range l {
		if !slices.Contains(those, v) {
			out = append(out, v)
		}
	}
	return out
}

// ownRequests leaves out what Chromium asks Google for itself, which is no
// part of a page.
func ownRequests(t *wiretap.Traffic) (out []*wiretap.Exchange) {
	for _, e := range t.Exchanges {
		u, err := url.Parse(e.URL)
		if err == nil && slices.Contains([]string{"content-autofill.googleapis.com", "accounts.google.com", "clients2.google.com", "optimizationguide-pa.googleapis.com", "update.googleapis.com", "safebrowsing.googleapis.com", "passwordsleakcheck-pa.googleapis.com"}, u.Hostname()) ||
			err == nil && u.Hostname() == "www.google.com" && strings.HasPrefix(u.Path, "/async/") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func firstLink(t *wiretap.Traffic, proto string) *wiretap.Link {
	for i, l := range t.Conns {
		if l.Proto == proto && l.Hello != nil && slices.ContainsFunc(ownRequests(t), func(e *wiretap.Exchange) bool { return e.Conn == i }) {
			return &t.Conns[i]
		}
	}
	return nil
}

// plainURL is short enough to read.
func plainURL(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

// pairUp finds the same request in both: by address, else without its query,
// whose values can be chance.
func pairUp(c, g []*wiretap.Exchange) (pairs [][2]*wiretap.Exchange, onlyC, onlyG []*wiretap.Exchange) {
	left := slices.Clone(g)
	found := make([]*wiretap.Exchange, len(c))
	base := func(s string) string { s, _, _ = strings.Cut(s, "?"); return s }
	for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, func(a, b string) bool { return base(a) == base(b) }} {
		for i, e := range c {
			if found[i] != nil {
				continue
			}
			if j := slices.IndexFunc(left, func(f *wiretap.Exchange) bool { return e.Method == f.Method && same(e.URL, f.URL) }); j >= 0 {
				found[i] = left[j]
				left = slices.Delete(left, j, j+1)
			}
		}
	}
	for i, e := range c {
		if found[i] != nil {
			pairs = append(pairs, [2]*wiretap.Exchange{e, found[i]})
		} else {
			onlyC = append(onlyC, e)
		}
	}
	return pairs, onlyC, left
}

// given is what the sites gave a browser: values that a browser sends back
// differ with each visit, and count as the same if each is the site's own.
type givenText []string

func given(t *wiretap.Traffic) (out givenText) {
	for _, e := range t.Exchanges {
		for _, h := range e.Answer {
			if strings.EqualFold(h.Name, "set-cookie") {
				out = append(out, h.Value)
			}
		}
		if b, err := e.Text(); err == nil && len(b) > 0 {
			out = append(out, string(b))
		}
	}
	return out
}

func (g givenText) plain(v string) string {
	if len(v) >= 8 && slices.ContainsFunc(g, func(s string) bool { return strings.Contains(s, v) }) {
		return "(as the site gave it)"
	}
	return v
}

func cookiesSet(e *wiretap.Exchange) string {
	var out []string
	for _, h := range e.Answer {
		if strings.EqualFold(h.Name, "set-cookie") {
			name, _, _ := strings.Cut(h.Value, "=")
			out = append(out, name)
		}
	}
	return strings.Join(out, " ")
}

func cookiesSent(e *wiretap.Exchange, g givenText) string {
	var out []string
	for _, h := range e.Headers {
		if strings.EqualFold(h.Name, "cookie") {
			for v := range strings.SplitSeq(h.Value, "; ") {
				name, value, _ := strings.Cut(v, "=")
				if v := g.plain(value); v != value {
					name += " (the site's)"
				}
				out = append(out, name)
			}
		}
	}
	slices.Sort(out) // a changed cookie goes to the end, so the order is as chance has it
	return strings.Join(out, "; ")
}

func body(e *wiretap.Exchange, g givenText) string {
	if !strings.HasPrefix(wiretap.Get(e.Headers, "content-type"), "application/x-www-form-urlencoded") {
		if len(e.Body) > 300 {
			return fmt.Sprintf("%d bytes", len(e.Body))
		}
		return string(e.Body)
	}
	var out []string
	for f := range strings.SplitSeq(string(e.Body), "&") {
		k, v, _ := strings.Cut(f, "=")
		if p, err := url.QueryUnescape(v); err == nil && g.plain(p) != p {
			v = g.plain(p)
		}
		out = append(out, k+"="+v)
	}
	return strings.Join(out, "&")
}
