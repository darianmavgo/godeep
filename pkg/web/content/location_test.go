package content

import (
	"cmp"
	"testing"
)

// Assigning an address to a window's location goes there, by whatever name
// the script knows the window.
// Assigned while the page loads, it takes the place of the page in the history,
// as in the HTML standard and in Chromium.
func TestAssignToLocation(t *testing.T) {
	for _, s := range []string{
		`window.location = "/a"`,
		`location = "/a"`,
		`self.location = "/a"`,
		`top.location = "/a"`,
		`document.location = "/a"`,
		`location.href = "/a"`,
		`(function() { "use strict"; var w = window; w.location = new URL("/a", location) })()`,
	} {
		p, err := LoadHTML(t.Context(), "https://example.test/x", "<!doctype html><script>"+s+";document.title = location.pathname</script>", nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.PendingNav != "https://example.test/a" || !p.PendingNavReplace {
			t.Errorf("%s: goes to %q (replace %v)", s, p.PendingNav, p.PendingNavReplace)
		}
		if p.Title != "/x" {
			t.Errorf("%s: location is not the page it is still on: path %q", s, p.Title)
		}
		p.Close()
	}
	p, err := LoadHTML(t.Context(), "https://example.test/x", `<!doctype html><script>location = "#part"; document.title = location.href</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.PendingNav != "" || p.Title != "https://example.test/x#part" {
		t.Errorf("a fragment: goes to %q, at %q", p.PendingNav, p.Title)
	}
}

// Setting a part of a window's location goes to the address that it makes, and
// what is no address is refused, as in Chromium's location.cc.
func TestLocationParts(t *testing.T) {
	for _, c := range [][2]string{
		{`location.search = "?q=1"`, "https://example.test/x?q=1#h"},
		{`"use strict"; location.search = "q='"`, "https://example.test/x?q=%27#h"},
		{`location.pathname = "a b"`, "https://example.test/a%20b?o#h"},
		{`location.host = "other.test:81"`, "https://other.test:81/x?o#h"},
		{`location.hostname = "other.test"`, "https://other.test/x?o#h"},
		{`location.port = 82`, "https://example.test:82/x?o#h"},
		{`location.protocol = "http"`, "http://example.test/x?o#h"},
		{`location.protocol = "ftp"`, ""},
		{`var a = location.assign; a("y")`, "https://example.test/sub/y"},
		{`location.hash = "a b"; document.title = location.hash`, "#a%20b"},
		{`location.hash = ""; document.title = location.href`, "https://example.test/x?o#"},
		{`document.title = [location + "", location.valueOf() === location, Object.hasOwn(location, Symbol.toPrimitive)]`, "https://example.test/x?o#h,true,true"},
		{`location.replace("y")`, "https://example.test/sub/y"},
		{`try { location.protocol = "1:" } catch (e) { document.title = e.name + ": " + e.message }`, "SyntaxError: Failed to set the 'protocol' property on 'Location': '1:' is an invalid protocol."},
		{`try { location = "http://a b:x/" } catch (e) { document.title = e.name + ": " + e.message }`, "SyntaxError: Failed to set the 'href' property on 'Location': 'http://a b:x/' is not a valid URL."},
		{`try { location.assign("http://[/") } catch (e) { document.title = e.name + ": " + e.message }`, "SyntaxError: Failed to execute 'assign' on 'Location': 'http://[/' is not a valid URL."},
	} {
		p, err := LoadHTML(t.Context(), "https://example.test/x?o#h", "<!doctype html><base href=/sub/><script>"+c[0]+"</script>", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := cmp.Or(p.PendingNav, p.Title); got != c[1] {
			t.Errorf("%s: %q, want %q", c[0], got, c[1])
		}
		p.Close()
	}
}
