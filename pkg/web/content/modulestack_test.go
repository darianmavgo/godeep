package content

import (
	"context"
	"strings"
	"testing"
)

// Errors of a module in the document name the document and its lines, as those of
// any other script in it.
func TestModuleInPageStack(t *testing.T) {
	const doc = "<!doctype html>\n<html>\n<body>\n<p>\n\n<script type=module>\nfunction foo(){\n  return new Error('x').stack;\n}\nwindow.a = foo();\nsetTimeout(() => window.b = foo());\nawait 0;\nwindow.c = foo();\n</script>"
	p, err := LoadHTML(context.Background(), "http://a.test/x.html", doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range map[string]string{"a": "10:12", "b": "11:29", "c": "13:12"} {
		got, err := p.EvalConsole("window." + x)
		if err != nil || !strings.Contains(got, "at foo (http://a.test/x.html:8:10)") || !strings.Contains(got, "http://a.test/x.html:"+want) {
			t.Errorf("%s: %s %v, want line %s", x, got, err, want)
		}
	}
}
