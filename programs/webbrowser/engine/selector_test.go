package engine

import (
	"testing"

	"golang.org/x/net/html"
)

func TestAttrSkipsForeignID(t *testing.T) {
	n := &html.Node{Type: html.ElementNode, Data: "div", Attr: []html.Attribute{
		{Namespace: "http://www.w3.org/2000/svg", Key: "id", Val: "foreign"},
		{Key: "ID", Val: "local"},
	}}
	v, ok := attr(n, "id")
	if !ok || v != "local" {
		t.Fatalf("attr = %q ok=%v, want local", v, ok)
	}
}

func TestParseNth(t *testing.T) {
	a, b, ok := parseNth([]cv{{token: token{Kind: tIdent, Value: "2n+1"}}})
	if !ok || a != 2 || b != 1 {
		t.Fatalf("2n+1: %d %d %v", a, b, ok)
	}
	a, b, ok = parseNth([]cv{{token: token{Kind: tIdent, Value: "odd"}}})
	if !ok || a != 2 || b != 1 {
		t.Fatalf("odd: %d %d %v", a, b, ok)
	}
}
