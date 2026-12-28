package fetch

import (
	"strings"
	"testing"
)

// TestFileAddress has the cases of Chromium's url/url_canon_unittest.cc (CanonicalizeFileURL)
// that begin with the scheme, and what its developer tools' tests ask for on Windows.
func TestFileAddress(t *testing.T) {
	for _, c := range []struct {
		drives   bool
		in, want string // want "": Chromium calls it invalid
	}{
		{true, `file:c:\foo\bar.html`, "file:///C:/foo/bar.html"},
		{true, `  File:c|////foo\bar.html`, "file:///C:////foo/bar.html"},
		{true, `file:`, "file:///"},
		{true, `file:UNChost/path`, "file://unchost/path"},
		{true, `file:c:foo/bar.html`, "file:///C:/foo/bar.html"},
		{true, `file:/\/\C:\\//foo\bar.html`, "file:///C:////foo/bar.html"},
		{true, `file:///foo/bar.txt`, "file:///foo/bar.txt"},
		{true, `FILE:/\/\7:\\//foo\bar.html`, ""},
		{true, `file:filer/home\me`, "file://filer/home/me"},
		{true, `file:///C:/foo/../../../bar.html`, "file:///C:/bar.html"},
		{true, "file:///C:/asdf#\xc2", "file:///C:/asdf#%EF%BF%BD"},
		{true, `file:///./s:`, "file:///S:"},
		{false, `file:///home/me`, "file:///home/me"},
		{false, `file:c:\foo\bar.html`, "file:///c:/foo/bar.html"},
		{false, `file:c|//foo\bar.html`, "file:///c%7C//foo/bar.html"},
		{false, `file:///./s:`, "file:///s:"},
		{false, `file://test`, "file://test/"},
		{false, `file://localhost`, "file://localhost/"},
		{false, `file://localhost/test`, "file://localhost/test"},
		{true, `file://C:\Users\a b\with%20space.html?q#x`, "file:///C:/Users/a%20b/with%20space.html?q#x"},
		{true, `file://localhost/C:/hello.txt`, "file:///C:/hello.txt"},
		{false, `file:///a/./b/../é.html`, "file:///a/%C3%A9.html"},
	} {
		got, ok := fileAddress(c.in, c.drives)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%q, drives %v: %q %v, want %q", c.in, c.drives, got, ok, c.want)
		}
	}
	for _, s := range []string{"https://a.test/ b", "files:x", "about:blank", ""} {
		if got := FileAddress(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func FuzzFileAddress(f *testing.F) {
	for _, s := range []string{`file:c|//foo\bar.html`, "file://a/%2e%2E/b?c#d", "file:///C:", "file:////"} {
		f.Add(s, true)
		f.Add(s, false)
	}
	f.Fuzz(func(t *testing.T, s string, drives bool) {
		at, ok := fileAddress(s, drives)
		if !ok {
			return
		}
		if !strings.HasPrefix(at, "file://") || strings.ContainsAny(at, " \"<>\t\n") {
			t.Errorf("%q is %q", s, at)
		}
	})
}
