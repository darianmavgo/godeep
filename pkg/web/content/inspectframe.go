package content

import (
	"net/http"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
)

// What the developer tools are told of how a page is shut off from others.

// FrameSecurity is that of a page. Of the opener and embedder policies it has the words of
// the headers, "" for none, and of those that are only reported likewise.
type FrameSecurity struct {
	Opener, OpenerReported, OpenerTo, OpenerReportedTo         string
	Embedder, EmbedderReported, EmbedderTo, EmbedderReportedTo string
	Policies                                                   fetch.CSPs
	Isolated                                                   bool // it may share memory between threads
	Features                                                   []Feature
}

// Feature is something a permissions policy may forbid.
type Feature struct {
	Name    string
	Allowed bool
	InFrame bool // the attributes of its frame, or the page around it, forbid it, not a header
}

// OpenerAndEmbedder is what an Opener of same-origin becomes with an Embedder.
const OpenerAndEmbedder = openerAndEmbedder

// policyHeaders are the headers of h that FrameSecurity is about.
func policyHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, name := range []string{openerHeader, embedderHeader, "Permissions-Policy"} {
		for _, name := range []string{name, name + "-Report-Only"} {
			if v := h.Values(name); len(v) > 0 {
				out[name] = slices.Clone(v)
			}
		}
	}
	return out
}

const (
	openerHeader   = "Cross-Origin-Opener-Policy"
	embedderHeader = "Cross-Origin-Embedder-Policy"
)

// Isolated reports whether p may share memory between threads.
func (p *Page) Isolated() bool { return p.isolation.group != nil && p.isolation.may }

// Security tells how p is shut off from others.
func (p *Page) Security() FrameSecurity {
	h := p.policyHeaders
	if p.self != nil {
		h = p.self.header
	}
	s := FrameSecurity{Policies: slices.Clone(p.csp), Embedder: p.isolation.embedder, Isolated: p.Isolated()}
	reported := func(name string) http.Header {
		return http.Header{name: h.Values(name + "-Report-Only")}
	}
	if p.secure {
		s.EmbedderReported = fetch.EmbedderPolicy(reported(embedderHeader))
		s.EmbedderTo, s.EmbedderReportedTo = fetch.ReportTo(h, embedderHeader), fetch.ReportTo(reported(embedderHeader), embedderHeader)
	}
	if p.secure && p.frameIn == nil {
		s.Opener, s.OpenerReported = fetch.OpenerPolicy(h), fetch.OpenerPolicy(reported(openerHeader))
		if s.Opener == "same-origin" && s.Embedder != "" {
			s.Opener = OpenerAndEmbedder
		}
		if s.OpenerReported == "same-origin" && (s.Embedder != "" || s.EmbedderReported != "") {
			s.OpenerReported = OpenerAndEmbedder
		}
		s.OpenerTo, s.OpenerReportedTo = fetch.ReportTo(h, openerHeader), fetch.ReportTo(reported(openerHeader), openerHeader)
	}
	allowed, _ := p.featurePolicy(h)["allowed"].([]string)
	for _, name := range fetch.Features {
		f := Feature{Name: name, Allowed: slices.Contains(allowed, name)}
		if !f.Allowed {
			_, said := fetch.PolicySays(h.Values("Permissions-Policy"), name, p.origin)
			f.InFrame = !said && name != "unload"
		}
		s.Features = append(s.Features, f)
	}
	for _, name := range strings.Fields("unbounded-element web-share") { // which document.featurePolicy doesn't name
		ok, said := fetch.PolicySays(h.Values("Permissions-Policy"), name, p.origin)
		s.Features = append(s.Features, Feature{Name: name, Allowed: ok || !said})
	}
	return s
}

// RelayoutBoundary is the element around n, or n itself, inside which Blink would lay out
// alone, or nil if n has no box. It is the document if there is none.
func (p *Page) RelayoutBoundary(n *dom.Node) *dom.Node {
	p.ensureBox()
	ix := p.boxIndex()
	if at := n; n != p.Doc {
		if n.Type != dom.TypeElement {
			at = n.Parent
		}
		if at == nil || ix.Box(at) == nil && p.Styles[at] == nil || p.boxless(at) || at.NS != "svg" && len(p.ContentQuads(n)) == 0 {
			return nil
		}
	}
	return layout.RelayoutBoundary(n, func(n *dom.Node) *css.Style { return p.Styles[n] }, ix.Box)
}

// Secure reports whether the page is a secure context (isSecureContext).
func (p *Page) Secure() bool { return p.secure }
