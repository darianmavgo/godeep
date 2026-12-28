package devtools

import (
	"encoding/base64"
	"net/url"

	"godeep/pkg/web/fetch"
)

// can answers the old questions whether a browser is able to do something.
func can(*Call) (any, error) { return map[string]any{"result": true}, nil }

// keepCertificate notes the certificates of the site that answered r. Those of the page before
// go with the first answer of a new one. n.mu is held.
func (n *network) keepCertificate(r *request, a *fetch.Answered) {
	if r.sent.Kind == "document" && r.sent.Frame == "" {
		clear(n.certs)
	}
	u, err := url.Parse(a.URL)
	if err != nil || a.TLS == nil || a.Given {
		return
	}
	at := fetch.Origin(u)
	if _, ok := n.certs[at]; ok {
		return
	}
	var l []string
	for _, c := range chainOf(a.TLS) {
		l = append(l, base64.StdEncoding.EncodeToString(c.Raw))
	}
	if n.certs == nil {
		n.certs = map[string][]string{}
	}
	n.certs[at] = l
}

// certificate gives the certificates of a site as the panel "Privacy and security" shows them.
func (n *network) certificate(c *Call) (any, error) {
	var in struct{ Origin string }
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	l := []string{}
	if u, err := url.Parse(in.Origin); err == nil {
		n.mu.Lock()
		defer n.mu.Unlock()
		l = append(l, n.certs[fetch.Origin(u)]...)
	}
	return map[string]any{"tableNames": l}, nil
}
