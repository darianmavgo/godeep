package dom

import (
	"strings"
	"testing"
)

// A document with a template keeps a second document for what is in its
// templates, and that one has itself. Nothing may follow it without end.
func TestDocumentWithTemplate(t *testing.T) {
	const markup = `<template><b>1</b><script>x</script></template><script>y</script><i>2</i>`
	doc, err := ParseString(markup)
	if err != nil {
		t.Fatal(err)
	}
	doc.SpendScripts(markup)
	n := 0
	var walk func(*Node)
	walk = func(e *Node) {
		if e.Tag == "script" {
			if n++; !e.Spent {
				t.Error("a script that would run:", e.OuterHTML())
			}
		}
		if e.Type == TypeElement && e.Content != nil {
			walk(e.Content)
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(doc)
	if n != 2 {
		t.Errorf("%d scripts, want 2", n)
	}
	if s := doc.InnerXML(); !strings.Contains(s, "<i>2</i>") {
		t.Errorf("the document as XML: %s", s)
	}
	if s := doc.Clone(true).XML(); !strings.Contains(s, "<b>1</b>") {
		t.Errorf("a copy as XML: %s", s)
	}
}
