package content

import (
	"context"
	"strings"
	"testing"
)

func TestSecurityMayGo(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"https://a.test/", "https://b.test/", true},
		{"https://a.test/", "file:///x", false},
		{"https://a.test/", "chrome://settings", false},
		{"https://a.test/", "data:text/html,x", false},
		{"https://a.test/", "view-source:https://a.test/", false},
		{"https://a.test/", "about:blank", true},
		{"https://a.test/x", "blob:https://a.test/1", true},
		{"https://a.test/", "blob:https://b.test/1", false},
		{"data:text/html,50%#9%", "file:///x", false},
		{"data:text/html,x", "GODEEPDATA:godeep.conf", false},
		{"data:text/html,x", "https://a.test/", true},
		{"data:text/html,x", "data:text/html,y", false},
		{"data:text/html,x", "blob:null/1", false},
		{"blob:https://a.test/1", "file:///x", false},
		{"blob:https://a.test/1", "https://a.test/", true},
		{"view-source:https://a.test/", "file:///x", false},
		{"file:///x", "file:///y", true},
	} {
		if got := MayGo(tc.from, tc.to); got != tc.want {
			t.Errorf("MayGo(%q, %q) = %v", tc.from, tc.to, got)
		}
	}
}

func TestDataDocuments(t *testing.T) {
	ctx := context.Background()
	p, err := LoadWithOptions(ctx, "data:text/html,<title>one two</title><body><script>document.title += location.protocol + origin + document.URL.length</script>", Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := p.Doc.InnerHTML(); !strings.Contains(got, "<title>one twodata:null126</title>") {
		t.Errorf("the page is %s", got)
	}
	blank, err := LoadWithOptions(ctx, "about:blank", Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = blank.Close()
}
