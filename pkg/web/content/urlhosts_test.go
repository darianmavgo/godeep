package content

import "testing"

// Hosts, schemes and queries come out as Chromium 162 writes them; the answers
// are those of that build.
func TestURLAsChromium(t *testing.T) {
	p := loadHTML(t, `<!doctype html>`)
	const show = `((s, b) => { try { return new URL(s, b).href } catch { return "refused" } })`
	var cases [][2]string
	for _, c := range [][2]string{
		{`"http://a b*c/"`, "http://a%20b%2Ac/"},
		{`"http://a\u2260b/"`, "http://xn--ab-miv/"},
		{`"http://%C3%9F.de/"`, "http://xn--zca.de/"},
		{`"http://\u1e9e.de/"`, "http://xn--zca.de/"},
		{`"http://1.\u06f1/"`, "http://1.xn--emb/"},
		{`"http://xn--a/"`, "http://xn--a/"},
		{`"http://ab--c/"`, "http://ab--c/"},
		{`"http://-a-/"`, "http://-a-/"},
		{`"http://a..b/"`, "http://a..b/"},
		{`"http://\u00ad/"`, "refused"},
		{`"http://a\u200cb/"`, "refused"},
		{`"http://" + "\u00e4".repeat(1300) + "/"`, "refused"},
		{`"http://a[b/"`, "refused"},
		{`"http://a%5Db/"`, "refused"},
		{`"non-special://\u00e9*/"`, "non-special://%C3%A9*/"},
		{`"non-special://a%zz*b c/"`, "refused"},
		{`"non-special:/..//p"`, "non-special:/.//p"},
		{`"foo:/?a'\"|"`, "foo:/?a%27%22|"},
		{`"http://h/#a'\"|^` + "`" + `{}"`, "http://h/#a'%22|^%60{}"},
		{`"http://us er:p|a's@h/"`, "http://us%20er:p%7Ca%27s@h/"},
	} {
		cases = append(cases, [2]string{show + "(" + c[0] + ")", c[1]})
	}
	cases = append(cases, [2]string{`new URL("blob:https://a:443/x").origin + " " + new URL("blob:x").origin`, "https://a null"})
	evals(t, p, cases)
}
