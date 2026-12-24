package content

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

var betweenRows = regexp.MustCompile(`(?s)^.*<tbody>|</tbody>.*$`)

func TestSourceMarkup(t *testing.T) {
	row := func(n, s string) string {
		return `<tr><td class="line-number" value="` + n + `"></td><td class="line-content">` + s + `</td></tr>`
	}
	tag := func(s string) string { return `<span class="html-tag">` + s + `</span>` }
	for _, tc := range []struct {
		in     string
		markup bool
		want   string
	}{
		{"<!DOCTYPE html>\n<p\n id=a>x &amp; y</p>\r\n", true,
			row("1", `<span class="html-doctype">&lt;!DOCTYPE html&gt;</span>`) +
				row("2", tag("&lt;p")) +
				row("3", tag(` <span class="html-attribute-name">id</span>=<span class="html-attribute-value">a</span>&gt;`)+"x &amp;amp; y"+tag("&lt;/p&gt;")) +
				row("4", "")},
		{`<a href="/b?c&amp;d" hidden>`, true, row("1", tag(`&lt;a <span class="html-attribute-name">href</span>=&#34;<a class="html-attribute-value html-external-link" target="_blank" href="https://a.test/b?c&amp;d" rel="noreferrer noopener">/b?c&amp;amp;d</a>&#34; <span class="html-attribute-name">hidden</span>&gt;`))},
		{"<script>if (a<b) '<p>'</script>\n\n<!-- <i> -->", true,
			row("1", tag("&lt;script&gt;")+"if (a&lt;b) &#39;&lt;p&gt;&#39;"+tag("&lt;/script&gt;")) + row("2", "<br>") + row("3", `<span class="html-comment">&lt;!-- &lt;i&gt; --&gt;</span>`)},
		{"<b>plain</b>", false, row("1", "&lt;b&gt;plain&lt;/b&gt;")},
	} {
		if got := betweenRows.ReplaceAllString(sourceMarkup("https://a.test/", tc.in, tc.markup), ""); got != tc.want {
			t.Errorf("%q\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
	if s := sourceMarkup("https://a.test/", `<a href="javascript:x()"><base href=/d/><img srcset="b.png 2x,c.png">`, true); strings.Contains(s, "javascript:x()\" rel") ||
		!strings.Contains(s, `href="https://a.test/d/b.png"`) || !strings.Contains(s, `href="https://a.test/d/c.png"`) {
		t.Error(s)
	}
}

func FuzzSourceMarkup(f *testing.F) {
	for _, s := range []string{"<a b='c", "<a =b=c d = \"\n\">", "</", "<p/", "<!", "<?x?>", "<textarea></p>", "<img srcset=', ,a'>"} {
		f.Add(s)
	}
	strip := strings.NewReplacer("\r\n", "", "\r", "", "\n", "")
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ContainsRune(s, 0) || strings.ToValidUTF8(s, "") != s {
			return
		}
		rows := betweenRows.ReplaceAllString(sourceMarkup("https://a.test/", s, true), "")
		got := unescapeTags(rows)
		if got != strip.Replace(s) {
			t.Errorf("%q is shown as %q", s, got)
		}
	})
}

// unescapeTags is the text of markup.
func unescapeTags(markup string) string {
	p, err := LoadHTMLWithOptions(context.Background(), "about:blank", "<table>"+markup+"</table>", Options{NoJS: true})
	if err != nil {
		return err.Error()
	}
	defer p.Close()
	return p.Doc.TextContent()
}

func TestViewSourcePage(t *testing.T) {
	srv, f := serveFiles(t, map[string]string{"/a.html": "<!doctype html><title>A</title>\n<script>document.title = 'ran'</script>\n<p>long " + strings.Repeat("word ", 6000)})
	p, err := LoadWithOptions(context.Background(), "view-source:"+srv.URL+"/a.html", Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	height := func() float64 { _, h := p.LayoutBox(800, nil).Extent(); return h }
	before := height()
	p.own.box.SetAttr("checked", "")
	p.workView()
	if after := height(); after <= before*2 {
		t.Errorf("wrapped it is %v high, before %v", after, before)
	}
	if p.Runtime != nil || p.ScriptsRun != 0 {
		t.Error("a script ran")
	}
}
