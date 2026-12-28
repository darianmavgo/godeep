package content

import (
	"net/http"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// A document sent as XML is read as XML: its styles may be in CDATA, and an
// SVG file is a page.
func TestXMLDocument(t *testing.T) {
	open := func(kind, src string) *Page {
		t.Helper()
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/x", src, Options{ViewportWidth: 400, ViewportHeight: 300, Header: http.Header{"Content-Type": {kind}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		p.LayoutBox(400, nil)
		return p
	}
	const xhtml = `<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Strict//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-strict.dtd">
<html xmlns="http://www.w3.org/1999/xhtml"><head><style type="text/css"><![CDATA[ div { height: 70px; width: 90px } ]]></style></head><body><div id="d"/><p id="p">a&nbsp;b</p></body></html>`
	p := open("application/xhtml+xml; charset=utf-8", xhtml)
	if _, _, w, h, _ := p.Rect(p.Doc.ByID("d")); w != 90 || h != 70 {
		t.Errorf("the div is %v x %v", w, h)
	}
	if s := p.Doc.ByID("p").TextContent(); s != "a\u00a0b" {
		t.Errorf("the entity gives %q", s)
	}
	if p = open("text/html", xhtml); p.Doc.IsXML() {
		t.Error("XHTML sent as HTML is read as XML")
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="100" height="50" fill="green"/></svg>`
	p = open("image/svg+xml", svg)
	if p.Doc.Children[0].Type != dom.TypeElement || p.lastBox == nil || p.lastBox.W != 400 || p.lastBox.H != 300 {
		t.Errorf("the box of an SVG document: %+v", p.lastBox)
	}
	if IsPage(XMLType(http.Header{"Content-Type": {"application/xml"}}, nil), "<a>feed</a>") {
		t.Error("XML without a page in it is shown as one")
	}
}
