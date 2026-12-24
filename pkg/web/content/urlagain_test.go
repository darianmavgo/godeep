package content

import "testing"

// A URL that is read again is a new one, not what a script made of the last.
func TestURLReadAgain(t *testing.T) {
	p := loadHTML(t, `<!doctype html>`)
	evals(t, p, [][2]string{
		{`(() => { const a = new URL("x/y?q#h", "https://a.b/c/"); a.pathname = "/z"; a.hash = ""; a.searchParams.set("n", 1); a.host = "o"; return a.href + " " + new URL("x/y?q#h", "https://a.b/c/").href; })()`, "https://o/z?q=&n=1 https://a.b/c/x/y?q#h"},
		{`(() => { const u = "https://a.b/c/d"; const b = new URL(u); b.pathname = "/"; return new URL("e", u).href + " " + new URL(u).href; })()`, "https://a.b/c/e https://a.b/c/d"},
		{`(() => { const o = []; for (const a of [["x", "no base"], ["//", "https://a"], ["x"], ["x", "no base"]]) try { new URL(...a) } catch (e) { o.push(e.message) } return o.join("|"); })()`,
			"Failed to construct 'URL': Invalid base URL|Failed to construct 'URL': Invalid URL|Failed to construct 'URL': Invalid URL|Failed to construct 'URL': Invalid base URL"},
		{`(() => { for (let i = 0; i < 700; i++) new URL("p" + i, "https://a.b/"); return new URL("p3", "https://a.b/").href + URL.canParse("p3") + URL.canParse("p3", "https://a.b/"); })()`, "https://a.b/p3falsetrue"},
	})
}
