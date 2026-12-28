package devtools

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
)

// The commands of Network that change how requests go: slower or not at all.

type conditions struct {
	Pattern string  `json:"urlPattern"`
	Offline bool    `json:"offline"`
	Latency float64 `json:"latency"` // ms
	Down    float64 `json:"downloadThroughput"`
	Up      float64 `json:"uploadThroughput"`
	Type    *string `json:"connectionType"`
}

func (c *conditions) of(id string) fetch.Conditions {
	return fetch.Conditions{ID: id, Offline: c.Offline, Latency: time.Duration(c.Latency * float64(time.Millisecond)), Down: c.Down, Up: c.Up}
}

func addressPattern(s string) (*fetch.AddressPattern, error) {
	p, err := fetch.NewAddressPattern(s)
	if err != nil {
		return nil, &Error{Code: invalidParams, Message: `Pattern "` + s + `" failed to parse as a URLPattern.`}
	}
	return p, nil
}

func (n *network) emulate(c *Call) (any, error) {
	if w := n.s.worker(); w != nil && w.Kind() == "worker" {
		return nil, errors.New("Not supported")
	}
	var p conditions
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	if n.s.kind() == "worker" { // it would be of all that the page has
		return nil, &Error{Code: serverError, Message: "Not supported"}
	}
	var rules []fetch.Conditions
	if p.Offline || p.Latency > 0 || p.Down > 0 || p.Up > 0 {
		rules = append(rules, p.of(""))
	}
	n.s.target.Watch().Emulate(n, rules)
	n.s.target.Watch().NoPeers(n, p.Offline)
	return n.state(c)
}

func (n *network) emulateByRule(c *Call) (any, error) {
	var p struct {
		Offline *bool        `json:"offline"`
		Rules   []conditions `json:"matchedNetworkConditions"`
		Peers   *bool        `json:"blockP2P"`
	}
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	ids, rules := []string{}, []fetch.Conditions{}
	for _, r := range p.Rules {
		if p.Offline != nil {
			r.Offline = *p.Offline
		}
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		rule := r.of(strings.ToUpper(hex.EncodeToString(b)))
		if r.Pattern != "" {
			var err error
			if rule.For, err = addressPattern(r.Pattern); err != nil {
				return nil, err
			}
		}
		ids, rules = append(ids, rule.ID), append(rules, rule)
	}
	n.s.target.Watch().Emulate(n, rules)
	n.s.target.Watch().NoPeers(n, p.Peers != nil && *p.Peers || p.Peers == nil && p.Offline != nil && *p.Offline)
	return map[string]any{"ruleIds": ids}, nil
}

var connectionTypes = map[string]bool{
	"none": true, "cellular2g": true, "cellular3g": true, "cellular4g": true, "bluetooth": true,
	"ethernet": true, "wifi": true, "wimax": true, "other": true,
}

// state is overrideNetworkState: what pages see of the network.
func (n *network) state(c *Call) (any, error) {
	var p conditions
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	if p.Type != nil && !connectionTypes[*p.Type] {
		return nil, &Error{Code: serverError, Message: "Unknown connection type"}
	}
	var now *fetch.Network
	if p.Offline || p.Latency > 0 || p.Down >= 0 || p.Up >= 0 {
		now = &fetch.Network{Offline: p.Offline, RTT: time.Duration(max(p.Latency, 0)) * time.Millisecond, Down: p.Down}
	}
	n.show(now)
	return nil, nil
}

func (n *network) show(now *fetch.Network) {
	n.shown = now != nil
	n.s.target.Watch().ShowNetwork(now)
	n.s.target.Do(func(p *content.Page) {
		if p != nil {
			p.NetworkChanged()
		}
	})
}

func (n *network) blockURLs(c *Call) (any, error) {
	var p struct {
		Patterns []struct {
			URL   string `json:"urlPattern"`
			Block bool   `json:"block"`
		} `json:"urlPatterns"`
		URLs []string `json:"urls"`
	}
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	rules := make([]*fetch.AddressPattern, len(p.Patterns))
	for i, r := range p.Patterns {
		var err error
		if rules[i], err = addressPattern(r.URL); err != nil {
			return nil, err
		}
	}
	if len(rules)+len(p.URLs) == 0 {
		n.s.target.Watch().Block(n, nil)
		return nil, nil
	}
	n.s.target.Watch().Block(n, func(u *url.URL) bool {
		for i, r := range rules {
			if r.Matches(u) {
				return p.Patterns[i].Block
			}
		}
		for _, s := range p.URLs {
			if holdsInTurn(u.String(), s) {
				return true
			}
		}
		return false
	})
	return nil, nil
}

// holdsInTurn reports whether s has the texts between the stars of pattern, in their order.
func holdsInTurn(s, pattern string) bool {
	if pattern == "" {
		return false
	}
	for part := range strings.SplitSeq(pattern, "*") {
		i := strings.Index(s, part)
		if i < 0 {
			return false
		}
		s = s[i+len(part):]
	}
	return true
}

// free has all go as without this client.
func (n *network) free() {
	w := n.s.target.Watch()
	w.Emulate(n, nil)
	if r := n.restrict.Swap(nil); r != nil {
		r.jar.Restrict(n, nil)
	}
	w.NoPeers(n, false)
	w.Block(n, nil)
	w.AddHeaders(n, nil)
	if n.direct {
		w.BypassWorkers(false)
	}
	if n.shown && w.ShowsNetwork() {
		n.show(nil)
	}
	n.direct = false
}

// controlCookies has the pages that come next get no cookies of other sites.
func (n *network) controlCookies(c *Call) (any, error) {
	var p struct {
		Restrict *bool `json:"enableThirdPartyCookieRestriction"`
	}
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	if p.Restrict == nil {
		return nil, need(c, "enableThirdPartyCookieRestriction")
	}
	if n.s.page != nil && n.s.page.CookieJar() != nil {
		n.restrict.Store(&restriction{n.s.page.CookieJar(), *p.Restrict})
	}
	return nil, nil
}

type restriction struct {
	jar *cookies.CookieJar
	on  bool
}

// restricts has what controlCookies said count for the page at address, which is asked for.
func (n *network) restricts(address string) {
	if r := n.restrict.Load(); r != nil {
		var u *url.URL
		if r.on {
			u, _ = url.Parse(address)
		}
		r.jar.Restrict(n, u)
	}
}

func (n *network) addHeaders(c *Call) (any, error) {
	var p struct {
		Headers map[string]any `json:"headers"`
	}
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	h := http.Header{}
	for k, v := range p.Headers {
		s, ok := v.(string)
		if ok && strings.EqualFold(k, "Referer") {
			var u *url.URL
			if u, _ = url.Parse(s); u == nil || u.Scheme == "" {
				continue
			}
			s = fetch.Resolve(u, u).String()
		}
		if ok {
			h.Set(k, s)
		}
	}
	n.s.target.Watch().AddHeaders(n, h)
	return nil, nil
}

func (n *network) bypassWorkers(c *Call) (any, error) {
	var p struct {
		Bypass bool `json:"bypass"`
	}
	if err := c.Bind(&p); err != nil {
		return nil, err
	}
	n.s.target.Watch().BypassWorkers(p.Bypass)
	n.direct = p.Bypass
	return nil, nil
}
