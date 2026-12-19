package dom

import "testing"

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
