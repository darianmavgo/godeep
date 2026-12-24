package dom

import (
	"strings"
	"testing"
)

func TestParseTree(t *testing.T) {
	doc, err := ParseString(`<!DOCTYPE html><html><head><title>T</title></head><body><div id="main" class="a b"><p>Hello <em>there</em></p></div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Type != TypeDocument {
		t.Fatalf("root type %v", doc.Type)
	}
	html := doc.First("html")
	if html == nil || html.Parent != doc {
		t.Fatal("html")
	}
	main := doc.ByID("main")
	if main == nil || main.Tag != "div" {
		t.Fatal("main")
	}
	cls := main.Classes()
	if len(cls) != 2 || cls[0] != "a" || cls[1] != "b" {
		t.Fatalf("class %v", cls)
	}
	p := main.First("p")
	if p == nil {
		t.Fatal("p")
	}
	if got := p.TextContent(); got != "Hello there" {
		t.Fatalf("text %q", got)
	}
	em := p.First("em")
	if em == nil || em.Parent != p || em.TextContent() != "there" {
		t.Fatal("em")
	}
	if doc.First("title").TextContent() != "T" {
		t.Fatal("title")
	}
}

// Attributes stay in the order they were written in, whatever the element.
func TestAttributeOrder(t *testing.T) {
	doc, _ := ParseString("<!doctype html><body>")
	for _, tag := range []string{"a", "b", "div", "font", "nobr"} {
		f, err := ParseFragment(doc.First("body"), "<"+tag+" title=1 class=2 @click=3 href=4>")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.Children[0].AttrNames(), " "); got != "title class @click href" {
			t.Errorf("<%s>: %s", tag, got)
		}
	}
	// Three of a kind stay open, whatever order they were written in.
	f, _ := ParseFragment(doc.First("body"), "<p><b x=1 y=2><b y=2 x=1><b x=1 y=2><b x=1 y=2>t<p>u")
	if got := f.Children[1].InnerHTML(); got != `<b y="2" x="1"><b x="1" y="2"><b x="1" y="2">u</b></b></b>` {
		t.Error(got)
	}
}
