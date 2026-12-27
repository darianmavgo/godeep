package content

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/fetch"
	skia "godeep/pkg/web/raster"
)

// siteManifest is what a page keeps of its web app manifest.
type siteManifest struct {
	asked string // the link that was loaded for first, as it names it
	// kept is the last good answer, for the link of; busy is the link that is being
	// loaded for, and wait those who want what comes.
	of, busy string
	kept     *ManifestAnswer
	wait     []func(*ManifestAnswer)
	icons    map[string][]byte // the icons that were tried, as PNG; empty if one is no good
}

// ManifestAnswer is what became of a page's manifest.
type ManifestAnswer struct {
	URL      string // "" without a manifest
	Errors   []ManifestError
	Data     string
	Manifest *Manifest // the default one if there is none, or none that can be read; nil if the page may have none
	Failed   bool      // it did not come, or can't be read
}

// loadManifest asks for the web app manifest that n, a link of the page in a
// tab, names. Gomium installs no apps, but sites are told that it was fetched,
// and pages, in their console, what is wrong with it, as in Chromium.
func (p *Page) loadManifest(n *dom.Node) {
	href := strings.TrimSpace(n.Get("href"))
	if href == "" || p.manifest.asked != "" || !hasWord(n.Get("rel"), "manifest") || p.iframeDepth > 0 || p.noJS || p.fetcher == nil || p.spawn == nil {
		return
	}
	p.manifest.asked = href
	p.fetchManifest(n, func(*ManifestAnswer) {})
}

func manifestLink(n *dom.Node) string {
	return strings.TrimSpace(n.Get("href")) + "\n" + strings.ToLower(n.Get("crossorigin"))
}

// AskManifest finds the page's manifest, loading it if that wasn't done. reply runs
// on the page's goroutine, perhaps at once.
func (p *Page) AskManifest(reply func(*ManifestAnswer)) {
	if p.Runtime == nil && p.EnsureJS() != nil { // what comes is handed over in turn with scripts
		reply(&ManifestAnswer{Failed: true})
		return
	}
	doc := p.documentURL()
	if doc == nil || doc.Host == "" && doc.Scheme != "file" || p.origin == "null" {
		reply(&ManifestAnswer{})
		return
	}
	n := p.manifestNode()
	switch {
	case n == nil || strings.TrimSpace(n.Get("href")) == "" || p.fetcher == nil || p.spawn == nil:
		reply(&ManifestAnswer{Manifest: defaultManifest(doc)})
	case p.manifest.kept != nil && p.manifest.of == manifestLink(n):
		reply(p.manifest.kept)
	default:
		p.fetchManifest(n, reply)
	}
}

// manifestNode is the first link to a manifest in the head.
func (p *Page) manifestNode() *dom.Node {
	if p.Doc == nil {
		return nil
	}
	for _, html := range p.Doc.Children {
		if html.Tag != "html" {
			continue
		}
		for _, head := range html.Children {
			if head.Tag != "head" {
				continue
			}
			for _, n := range head.Children {
				if n.Tag == "link" && hasWord(n.Get("rel"), "manifest") {
					return n
				}
			}
			return nil
		}
	}
	return nil
}

func defaultManifest(doc *url.URL) *Manifest {
	m, _ := readManifest("{ }", doc, doc)
	return m
}

func (p *Page) fetchManifest(n *dom.Node, reply func(*ManifestAnswer)) {
	link := manifestLink(n)
	k := &p.manifest
	if k.busy == link {
		k.wait = append(k.wait, reply)
		return
	}
	k.busy = link
	k.wait = append(k.wait, reply)
	href, doc := strings.TrimSpace(n.Get("href")), p.documentURL()
	ctx, from := p.loading(), p.from(n)
	from.cors, from.omit = true, from.crossorigin != "use-credentials"
	from.priority = "style_late" // of the same value
	from.answered = nil
	p.spawn(func(context.Context) {
		var kind string
		from.answered = func(res *fetch.Response, _ error) {
			if res != nil && res.Header != nil {
				kind = res.Header.Get("Content-Type")
			}
		}
		body, meta, err := p.fetchSubresourceWithMeta(ctx, href, "manifest", from, "*/*", "", "", true)
		a := &ManifestAnswer{}
		at, bad := url.Parse(meta.URL)
		switch {
		case meta.Status >= 400 && !errors.Is(err, fetch.ErrCORS):
			p.AddConsole("error", fmt.Sprintf("Manifest fetch from %s failed, code %d", meta.URL, meta.Status))
			a.URL, a.Failed, a.Manifest = meta.URL, true, defaultManifest(doc)
		case err != nil || bad != nil:
			a.URL, a.Failed, a.Manifest = meta.URL, true, defaultManifest(doc)
		default:
			if at.Scheme == "" { // from a data: address
				at = &url.URL{Scheme: "data", Opaque: strings.TrimPrefix(href, "data:")}
			}
			a.URL = at.String()
			a.read(body, kind, at, doc)
			for _, e := range a.Errors {
				level := "warning"
				if e.Critical {
					level = "error"
				}
				p.noteAt(level, "Manifest: "+e.Message, a.URL, e.Line)
			}
		}
		p.post(func() {
			if k.busy != link {
				return // another link has come since
			}
			k.busy = ""
			if !a.Failed {
				k.of, k.kept = link, a
			}
			wait := k.wait
			k.wait = nil
			for _, reply := range wait {
				reply(a)
			}
		})
	})
}

// read reads the manifest in body, of a Content-Type, for the document at doc.
func (a *ManifestAnswer) read(body []byte, kind string, at, doc *url.URL) {
	charset := marked(body)
	if charset == "" {
		charset = charsetOf(kind)
	}
	if len(body) >= 3 { // Chromium waits for three bytes, in case they are a byte order mark
		a.Data = decodeAs(charset, body)
	}
	if a.Manifest, a.Errors = readManifest(a.Data, at, doc); a.Manifest == nil {
		a.Failed, a.Manifest = true, defaultManifest(doc)
	}
}

// Protocol is the answer to the DevTools protocol's Page.getAppManifest.
func (a *ManifestAnswer) Protocol() any {
	errs := []map[string]any{}
	useless := false
	for _, e := range a.Errors {
		critical := 0
		if e.Critical {
			critical, useless = 1, true
		}
		errs = append(errs, map[string]any{"message": e.Message, "critical": critical, "line": e.Line, "column": e.Column})
	}
	out := map[string]any{"url": a.URL, "errors": errs, "manifest": map[string]any{}}
	if !useless {
		out["data"] = a.Data
	}
	if a.Manifest != nil {
		out["manifest"] = a.Manifest.protocol()
		out["parsed"] = map[string]any{"scope": a.Manifest.Scope}
	}
	return out
}

func rgbaText(c color.NRGBA) string {
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", c.R, c.G, c.B, strconv.FormatFloat(float64(c.A)/255, 'g', -1, 64))
}

func (m *Manifest) protocol() map[string]any {
	out := map[string]any{"dir": m.Dir, "display": m.Display, "id": m.ID, "orientation": m.Orientation, "preferRelatedApplications": m.PreferRelated, "scope": m.Scope, "startUrl": m.StartURL}
	text := func(o map[string]any, key string, s *string) {
		if s != nil {
			o[key] = *s
		}
	}
	list := func(o map[string]any, key string, n int, of func(i int) any) {
		if n == 0 {
			return
		}
		l := make([]any, n)
		for i := range l {
			l[i] = of(i)
		}
		o[key] = l
	}
	picture := func(ic ManifestImage) any {
		var sizes []string
		for _, s := range ic.Sizes {
			sizes = append(sizes, fmt.Sprintf("%dx%d", s[0], s[1]))
		}
		return map[string]any{"url": ic.URL, "type": ic.Type, "sizes": strings.Join(sizes, " ")}
	}
	filters := func(o map[string]any, key string, l []ManifestFilter) {
		list(o, key, len(l), func(i int) any { return map[string]any{"name": l[i].Name, "accepts": l[i].Accepts} })
	}
	text(out, "name", m.Name)
	text(out, "shortName", m.ShortName)
	text(out, "description", m.Description)
	if m.Lang != "" {
		out["lang"] = m.Lang
	}
	if m.Launch != "" {
		out["launchHandler"] = map[string]any{"clientMode": m.Launch}
	}
	if m.Theme != nil {
		out["themeColor"] = rgbaText(*m.Theme)
	}
	if m.Background != nil {
		out["backgroundColor"] = rgbaText(*m.Background)
	}
	list(out, "displayOverrides", len(m.Overrides), func(i int) any { return m.Overrides[i] })
	list(out, "icons", len(m.Icons), func(i int) any { return picture(m.Icons[i]) })
	list(out, "fileHandlers", len(m.Files), func(i int) any {
		f := m.Files[i]
		o := map[string]any{"action": f.Action, "name": f.Name, "launchType": f.Launch}
		filters(o, "accepts", f.Accepts)
		return o
	})
	list(out, "protocolHandlers", len(m.Protocols), func(i int) any {
		return map[string]any{"protocol": m.Protocols[i][0], "url": m.Protocols[i][1]}
	})
	list(out, "scopeExtensions", len(m.Extensions), func(i int) any {
		return map[string]any{"origin": m.Extensions[i], "hasOriginWildcard": false}
	})
	list(out, "screenshots", len(m.Screenshots), func(i int) any {
		o := map[string]any{"image": picture(m.Screenshots[i].Image), "formFactor": m.Screenshots[i].FormFactor}
		text(o, "label", m.Screenshots[i].Label)
		return o
	})
	if s := m.Share; s != nil {
		o := map[string]any{"action": s.Action, "method": s.Method, "enctype": s.Enctype}
		text(o, "title", s.Title)
		text(o, "text", s.Text)
		text(o, "url", s.URL)
		filters(o, "files", s.Files)
		out["shareTarget"] = o
	}
	list(out, "relatedApplications", len(m.Related), func(i int) any {
		o := map[string]any{"url": m.Related[i].URL}
		text(o, "id", m.Related[i].ID)
		return o
	})
	list(out, "shortcuts", len(m.Shortcuts), func(i int) any { return map[string]any{"name": m.Shortcuts[i].Name, "url": m.Shortcuts[i].URL} })
	return out
}

// AskInstallable finds what keeps the page from being installed as an app: ids that
// Chromium has for it (components/webapps/browser/installable). reply runs on the
// page's goroutine.
func (p *Page) AskInstallable(reply func(ids []string)) {
	p.AskManifest(func(a *ManifestAnswer) {
		var ids []string
		if !fetch.SecureContext(p.URL) {
			ids = append(ids, "not-from-secure-origin")
		}
		const failed = "manifest-parsing-or-network-error"
		if a.Failed || a.Manifest == nil {
			ids = append(ids, failed)
		}
		switch {
		case a.Manifest == nil:
		case a.URL == "":
			if !a.Failed {
				ids = append(ids, "no-manifest")
			}
		default:
			ids = append(ids, a.Manifest.problems()...)
		}
		if a.URL == "" {
			reply(ids)
			return
		}
		var ic *ManifestImage
		if a.Manifest != nil {
			ic = a.Manifest.icon(false)
		}
		p.tryIcon(ic, func(png []byte) {
			if len(png) == 0 {
				ids = append(ids, "no-acceptable-icon")
			}
			reply(ids)
		})
	})
}

// AskIcon finds the icon that the page's app would have, as PNG; empty if there is
// none. reply runs on the page's goroutine.
func (p *Page) AskIcon(reply func(png []byte)) {
	p.AskManifest(func(a *ManifestAnswer) {
		if a.Manifest == nil {
			reply(nil)
			return
		}
		p.tryIcon(a.Manifest.icon(false), reply)
	})
}

// noteAt is a note of the browser about a line of an address.
func (p *Page) noteAt(level, text, address string, line int) {
	p.logConsole(level, text)
	p.showNote(FromOther, level, text, address, line)
	p.showConsole(level, text, FromOther)
}

// tryIcon loads the icon of an app to see whether it will do.
func (p *Page) tryIcon(ic *ManifestImage, reply func(png []byte)) {
	if ic == nil || p.fetcher == nil || p.spawn == nil {
		reply(nil)
		return
	}
	at := ic.URL
	if png, known := p.manifest.icons[at]; known {
		reply(png)
		return
	}
	ctx, from := p.loading(), p.from(nil)
	p.spawn(func(context.Context) {
		body, meta, err := p.fetchSubresourceWithMeta(ctx, at, "image", from, "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8", "", "", false)
		var out bytes.Buffer
		why := " (Download error or resource isn't a valid image)"
		if err == nil && meta.Status < 400 {
			if img, format, err := skia.Decode(body); err == nil {
				why = " (Resource size is not correct - typo in the Manifest?)"
				sizes := skia.ICOSizes(body)
				if sizes == nil {
					sizes = []image.Point{img.Bounds().Size()}
				}
				for _, s := range sizes {
					if long, short := max(s.X, s.Y), min(s.X, s.Y); format == "svg" || short > 0 && long >= manifestIconLeast && long <= 5*short {
						why = ""
						_ = png.Encode(&out, img)
						break
					}
				}
			}
		}
		if why != "" {
			p.AddConsole("warning", "Error while trying to use the following icon from the Manifest: "+at+why)
		}
		p.post(func() {
			if p.manifest.icons == nil {
				p.manifest.icons = map[string][]byte{}
			}
			p.manifest.icons[at] = out.Bytes()
			reply(out.Bytes())
		})
	})
}

// refused writes to the console that a site did not let the page have what it
// asked for with CORS, as Chromium does.
func (p *Page) refused(err error, dest, address string) {
	kind := dest
	switch dest {
	case "style":
		kind = "CSS stylesheet"
	case "empty":
		kind = "link element resource"
	case "track":
		kind = "text track"
	}
	p.AddNote(FromJavaScript, "error", fetch.CORSMessage(err, kind, address, p.toldOrigin()))
	p.corsIssue(err, address, p.toldOrigin())
}
