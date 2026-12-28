package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
)

// moduleNames is what the names of modules mean on a page: its import maps
// ("import maps" in the HTML standard). Downloads ask it from goroutines of
// their own.
type moduleNames struct {
	mu        sync.Mutex
	imports   nameMap
	scopes    map[string]nameMap
	integrity map[string]string // by address
	// asked is what has been resolved so far. A later map can't change it.
	asked map[askedName]bool
}

// nameMap is a map from names and addresses to addresses; "" for none, which
// is not the same as a name that isn't there.
type nameMap map[string]string

type askedName struct {
	base, name string
	prefixes   bool // a key that ends in a slash can stand for it
}

func isImportMap(n *dom.Node) bool {
	return n.Tag == "script" && strings.EqualFold(strings.TrimSpace(n.Get("type")), "importmap")
}

// addImportMap takes in the import map of the script element s. dynamic: a script
// made that.
func (p *Page) addImportMap(s *dom.Node, dynamic bool) {
	_, _ = p.Runtime.Call("__markStarted", p.JSDOM.ID(s))
	fails := func(kind, why string) {
		msg, _ := json.Marshal("Failed to parse import map: " + why)
		_ = p.Runtime.Eval("throw new "+kind+"("+string(msg)+")", p.URL)
	}
	if s.HasAttr("src") {
		p.Warnings = append(p.Warnings, "External import maps are not yet supported.")
		_, _ = p.Runtime.Call("__loaded", p.JSDOM.ID(s), false)
		return
	}
	code, ok := p.scriptCode(s, false)
	if !ok {
		return
	}
	if !p.inlineAllowed(s, "script-src-elem", code, dynamic) {
		return
	}
	var top any
	if err := json.Unmarshal([]byte(code), &top); err != nil {
		fails("SyntaxError", "invalid JSON: "+err.Error())
		return
	}
	m, warnings, err := parseImportMap(top, p.Base)
	p.Warnings = append(p.Warnings, warnings...)
	if err != nil {
		fails("TypeError", err.Error())
		return
	}
	p.names.merge(m)
}

// parseImportMap makes an import map of what its JSON holds.
func parseImportMap(top any, base *url.URL) (m *moduleNames, warnings []string, err error) {
	warn := func(format string, a ...any) { warnings = append(warnings, "import map: "+fmt.Sprintf(format, a...)) }
	object := func(in map[string]any, name string) map[string]any {
		v, ok := in[name]
		if !ok || err != nil {
			return nil
		}
		o, ok := v.(map[string]any)
		if !ok {
			err = fmt.Errorf("%q top-level key needs to be a JSON object.", name)
		}
		return o
	}
	o, ok := top.(map[string]any)
	if !ok {
		return nil, nil, errors.New("top-level value needs to be a JSON object.")
	}
	names := func(in map[string]any) nameMap {
		out := nameMap{}
		for k, v := range in {
			key := k
			if u := addressLike(k, base); u != nil {
				key = u.String()
			}
			if k == "" {
				warn("a key is empty")
				continue
			}
			out[key] = ""
			s, ok := v.(string)
			if !ok {
				warn("the address of %q is not a string", k)
				continue
			}
			u := addressLike(s, base)
			if u == nil {
				warn("%q is not a valid address for %q", s, k)
				continue
			}
			if strings.HasSuffix(k, "/") && !strings.HasSuffix(u.String(), "/") {
				warn("the address of %q doesn't end in a slash", k)
				continue
			}
			out[key] = u.String()
		}
		return out
	}
	m = &moduleNames{imports: names(object(o, "imports")), scopes: map[string]nameMap{}, integrity: map[string]string{}}
	for k, v := range object(o, "scopes") {
		in, ok := v.(map[string]any)
		if !ok {
			err = fmt.Errorf("the value of the %q scope prefix needs to be a JSON object.", k)
			break
		}
		u := parseAddress(k, base)
		if u == nil {
			warn("%q is not a valid scope", k)
			continue
		}
		m.scopes[u.String()] = names(in)
	}
	for k, v := range object(o, "integrity") {
		u, s := addressLike(k, base), ""
		if s, ok = v.(string); u == nil || !ok {
			warn("the integrity of %q is not valid", k)
			continue
		}
		m.integrity[u.String()] = s
	}
	return m, warnings, err
}

// merge adds the map n, without what would change names that have been
// resolved, and without what an earlier map says already.
func (m *moduleNames) merge(n *moduleNames) {
	m.mu.Lock()
	defer m.mu.Unlock()
	add := func(to, from nameMap, base string) nameMap {
		if to == nil {
			to = nameMap{}
		}
	keys:
		for k, v := range from {
			for a := range m.asked {
				if (base == "" || inScope(a.base, base)) && (k == a.name || a.prefixes && strings.HasSuffix(k, "/") && strings.HasPrefix(a.name, k)) {
					continue keys
				}
			}
			if _, ok := to[k]; !ok {
				to[k] = v
			}
		}
		return to
	}
	for k, v := range n.scopes {
		if m.scopes == nil {
			m.scopes = map[string]nameMap{}
		}
		m.scopes[k] = add(m.scopes[k], v, k)
	}
	m.imports = add(m.imports, n.imports, "")
	for k, v := range n.integrity {
		if m.integrity == nil {
			m.integrity = map[string]string{}
		}
		if _, ok := m.integrity[k]; !ok {
			m.integrity[k] = v
		}
	}
}

func inScope(base, scope string) bool {
	return base == scope || strings.HasSuffix(scope, "/") && strings.HasPrefix(base, scope)
}

// integrityOf is what the import maps say about the content of address.
func (m *moduleNames) integrityOf(address string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.integrity[address]
}

// resolve gives the address of the module that spec names in the one at from,
// which is not an address if it is a script in the page; page is then its base.
func (m *moduleNames) resolve(from, spec string, page *url.URL) (string, error) {
	base := page
	if strings.Contains(from, ":") {
		if u, err := url.Parse(from); err == nil {
			base = u
		}
	}
	as := addressLike(spec, base)
	name, prefixes := spec, true
	if as != nil {
		name, prefixes = as.String(), isWebScheme(as.Scheme)
	}
	at := ""
	if base != nil {
		at = base.String()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	asked := func() {
		if m.asked == nil {
			m.asked = map[askedName]bool{}
		}
		m.asked[askedName{at, name, prefixes}] = true
	}
	var scopes []string
	for k := range m.scopes {
		if inScope(at, k) {
			scopes = append(scopes, k)
		}
	}
	slices.Sort(scopes)
	for _, k := range slices.Backward(scopes) {
		if to, ok, err := m.scopes[k].match(name, prefixes); ok || err != nil {
			asked()
			return to, err
		}
	}
	to, ok, err := m.imports.match(name, prefixes)
	if !ok && err == nil {
		if as == nil {
			return "", fmt.Errorf("Failed to resolve module specifier %q. Relative references must start with either \"/\", \"./\", or \"../\".", spec)
		}
		to = name
	}
	asked()
	return to, err
}

// match looks name up: itself, or else the longest key with a slash at its end
// that it begins with, if prefixes is set.
func (l nameMap) match(name string, prefixes bool) (to string, ok bool, err error) {
	key := name
	if to, ok = l[name]; !ok && prefixes {
		key = ""
		for k := range l {
			if len(k) > len(key) && strings.HasSuffix(k, "/") && strings.HasPrefix(name, k) {
				key = k
			}
		}
		to, ok = l[key]
	}
	if !ok {
		return "", false, nil
	}
	fails := func(why string) (string, bool, error) {
		return "", true, fmt.Errorf("Failed to resolve module specifier %q: %s", name, why)
	}
	if to == "" {
		return fails("Import Map: \"" + key + "\" matches with an entry whose address is not valid.")
	}
	if key == name {
		return to, true, nil
	}
	base, err := url.Parse(to)
	if err != nil {
		return fails(err.Error())
	}
	u := parseAddress(name[len(key):], base)
	if u == nil {
		return fails("Import Map: the address is not valid.")
	}
	if s := u.String(); strings.HasPrefix(s, to) {
		return s, true, nil
	}
	return fails("Import Map: \"" + key + "\" matches, but the address backtracks above its own.")
}

// addressLike is the address that s is, if it is one and not a bare name.
func addressLike(s string, base *url.URL) *url.URL {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return parseAddress(s, base)
	}
	return parseAddress(s, nil)
}

func isWebScheme(s string) bool {
	switch s {
	case "http", "https", "ws", "wss", "ftp", "file":
		return true
	}
	return false
}

// parseAddress is s as an address, written in the one way there is for it; nil
// if it isn't one.
func parseAddress(s string, base *url.URL) *url.URL {
	s = strings.TrimSpace(s)
	if scheme, rest, ok := strings.Cut(s, ":"); ok && isWebScheme(strings.ToLower(scheme)) && !strings.EqualFold(scheme, "file") {
		// Any number of slashes will do, and the host may be escaped.
		rest = strings.TrimLeft(rest, "/\\")
		end := strings.IndexAny(rest, "/\\?#")
		if end < 0 {
			end = len(rest)
		}
		host, err := url.PathUnescape(rest[:end])
		if err != nil {
			return nil
		}
		s = scheme + "://" + host + rest[end:]
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	if u.Scheme == "" {
		if base == nil || base.Opaque != "" || base.Scheme == "" {
			return nil
		}
		u = base.ResolveReference(u)
	}
	if !isWebScheme(u.Scheme) {
		return u
	}
	if u.Host == "" && u.Scheme != "file" {
		return nil
	}
	c := *u
	c.Host = strings.ToLower(c.Host)
	if h, port, err := net.SplitHostPort(c.Host); err == nil {
		if port == "" || port == map[string]string{"http": "80", "ws": "80", "https": "443", "wss": "443", "ftp": "21"}[c.Scheme] {
			if c.Host = h; strings.Contains(h, ":") {
				c.Host = "[" + h + "]"
			}
		}
	}
	if c.Path == "" {
		c.Path = "/"
	}
	if strings.Contains(c.Path, "/.") {
		c = *c.ResolveReference(&url.URL{Path: c.Path, RawPath: c.RawPath, RawQuery: c.RawQuery, ForceQuery: c.ForceQuery, Fragment: c.Fragment, RawFragment: c.RawFragment})
	}
	return &c
}
