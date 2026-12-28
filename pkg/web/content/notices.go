package content

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// What Chromium's console says of a document's headers, links and frames that it
// can do nothing with.

func (p *Page) tellNotices(l []fetch.Notice) {
	for _, n := range l {
		p.AddConsole(n.Level, n.Text)
	}
}

// noticeHeaders tells of the permissions policies in the headers of the document.
func (p *Page) noticeHeaders(h http.Header) {
	p.tellNotices(fetch.PolicyNotices(h.Values("Feature-Policy"), h.Values("Permissions-Policy"), false))
	p.tellNotices(fetch.PolicyNotices(h.Values("Feature-Policy-Report-Only"), h.Values("Permissions-Policy-Report-Only"), true))
}

// noticeParsed tells of the elements in k, which the parser made.
func (p *Page) noticeParsed(k *dom.Node) {
	k.Walk(func(n *dom.Node) {
		switch n.Tag {
		case "link":
			p.noticePreload(n)
		case "iframe":
			p.noticeAllow(n, n.Get("allow"))
		case "form":
			p.noticeForm(n, n.Get("action"))
		case "use":
			p.noticeUse(cmp.Or(n.Get("href"), n.Get("xlink:href")), n)
		}
	})
}

// noticeUse tells of ref, what an SVG use element shows; n is the element if the parser made it.
func (p *Page) noticeUse(ref string, n *dom.Node) {
	if len(ref) > 5 && strings.EqualFold(ref[:5], "data:") {
		p.deprecated("DataUrlInSvgUse", n)
	}
}

// noticeAllow tells of allow, what a frame's attribute of that name is.
func (p *Page) noticeAllow(n *dom.Node, allow string) {
	if allow == "" {
		return
	}
	l, named := fetch.AllowNotices(allow)
	if n.HasAttr("allowfullscreen") && slices.Contains(named, "fullscreen") {
		l = append(l, fetch.Notice{Level: "warn", Text: "Allow attribute will take precedence over 'allowfullscreen'."})
	}
	if n.HasAttr("allowpaymentrequest") && slices.Contains(named, "payment") {
		l = append(l, fetch.Notice{Level: "warn", Text: "Allow attribute will take precedence over 'allowpaymentrequest'."})
	}
	line := 0
	if n.Line != 0 || n.Col != 0 {
		line = int(n.Line) + 1
	}
	for _, x := range l {
		p.noteLine(FromOther, x.Level, x.Text, p.address(), line)
	}
}

// noticePreload tells of a link that says to preload nothing that there is
// (PreloadHelper::PreloadIfNeeded).
func (p *Page) noticePreload(n *dom.Node) {
	if hasWord(n.Get("rel"), "modulepreload") {
		p.noticeModule(n)
		return
	}
	if !hasWord(n.Get("rel"), "preload") {
		return
	}
	as := strings.ToLower(n.Get("as"))
	if as != "image" || n.Get("imagesrcset") == "" {
		href := strings.TrimSpace(n.Get("href"))
		if _, err := url.Parse(href); err != nil || href == "" {
			p.AddConsole("warn", "<link rel=preload> has an invalid `href` value")
			return
		}
	}
	if !p.matches(n) {
		return
	}
	switch as {
	case "image", "script", "style", "track", "font", "fetch":
		if !p.usable(n) {
			p.AddConsole("warn", "<link rel=preload> has an unsupported `type` value")
		} else if n.Get("integrity") != "" && (as == "image" || as == "track" || as == "fetch") {
			p.AddConsole("warn", "The `integrity` attribute is currently ignored for preload destinations that do not support subresource integrity. See https://crbug.com/981419 for more information")
		}
	case "audio", "audioworklet", "document", "embed", "manifest", "object", "paintworklet", "report", "sharedworker", "video", "worker", "xslt":
		p.AddConsole("warn", "<link rel=preload> uses an unsupported `as` value")
	default:
		p.AddConsole("warn", "<link rel=preload> must have a valid `as` value")
	}
}

// noticeModule is noticePreload for a module.
func (p *Page) noticeModule(n *dom.Node) {
	href := strings.TrimSpace(n.Get("href"))
	if href == "" {
		p.AddConsole("warn", "<link rel=modulepreload> has no `href` value")
		return
	}
	switch as := strings.ToLower(n.Get("as")); as {
	case "", "script", "style", "json":
	default:
		p.AddConsole("warn", "<link rel=modulepreload> has an invalid `as` value "+as)
		return
	}
	if _, err := url.Parse(href); err != nil {
		p.AddConsole("warn", "<link rel=modulepreload> has an invalid `href` value ")
	}
}

// noticeSandbox tells of a frame of the page's own origin whose sandbox keeps
// nothing in.
func (p *Page) noticeSandbox(n *dom.Node, src frameSource) {
	if tokens := strings.ToLower(n.Get("sandbox")); len(p.ancestors) == 0 && hasWord(tokens, "allow-scripts") && hasWord(tokens, "allow-same-origin") && p.ownFrame(n, src) {
		at := src.url
		if u, err := p.Base.Parse(src.url); err == nil && src.url != "" {
			at = u.String()
		}
		p.noteLine(FromSecurity, "warn", "An iframe which has both allow-scripts and allow-same-origin for its sandbox attribute can escape its sandboxing.", at, 0)
	}
}

// noticeMeta tells of an old name for an app's page once the page has loaded.
func (p *Page) noticeMeta() {
	if len(p.ancestors) > 0 {
		return
	}
	capable := ""
	p.Doc.Walk(func(n *dom.Node) {
		if n.Tag != "meta" || !strings.EqualFold(n.Get("content"), "yes") {
			return
		}
		switch name := n.Get("name"); {
		case name == "mobile-web-app-capable", name == "apple-mobile-web-app-capable" && capable == "":
			capable = name
		}
	})
	if capable == "apple-mobile-web-app-capable" {
		p.AddConsole("warn", `<meta name="apple-mobile-web-app-capable" content="yes"> is deprecated. Please include <meta name="mobile-web-app-capable" content="yes">`)
	}
}

// featurePolicy is what document.featurePolicy knows: all features, and those that
// the page may use.
func (p *Page) featurePolicy(h http.Header) map[string]any {
	header := h.Values("Permissions-Policy")
	own := len(p.ancestors) == 0 || p.ancestors[0] == p.origin
	var allowed []string
	for _, f := range fetch.Features {
		if ok, said := fetch.PolicySays(header, f, p.origin); said && ok || !said && f != "unload" && (own || slices.Contains(everywhere, f)) {
			allowed = append(allowed, f)
		}
	}
	return map[string]any{"features": fetch.Features, "allowed": allowed, "everywhere": everywhere}
}

// everywhere are the features that frames of other origins have too.
var everywhere = strings.Fields(`focus-without-user-activation ch-save-data deferred-fetch-minimal ch-ua private-state-token-issuance ch-ua-platform gamepad
	aria-notify ch-ua-high-entropy-values ch-ua-mobile private-state-token-redemption storage-access sync-xhr picture-in-picture media-playback-while-not-visible`)
