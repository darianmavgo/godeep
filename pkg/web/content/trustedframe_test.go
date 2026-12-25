package content

import (
	"strings"
	"testing"
	"time"
)

// TestAddressForFrame is about whose rules count for a javascript: address that
// the script of one frame gives another: as in Chromium those of both, but only
// the one that gives it says whether it has to be trusted.
func TestAddressForFrame(t *testing.T) {
	frame := func(name, csp, policy, script string) string {
		s := "<!doctype html>"
		if csp != "" {
			s += `<meta http-equiv=Content-Security-Policy content="` + csp + `">`
		}
		s += "<script>"
		if policy != "" {
			s += `trustedTypes.createPolicy("default", { createScript: (s) => s.replace("plain", "` + policy + `") });`
		}
		s += script + "</script>"
		return `<iframe name=` + name + ` srcdoc="` + strings.NewReplacer("&", "&amp;", `"`, "&quot;").Replace(s) + `"></iframe>`
	}
	const trust, own = "require-trusted-types-for 'script'", "function lead() { location = `javascript:top.told('plain')`; }"
	const give, ask = "function go() { parent.frames.target.location = `javascript:top.told('plain')`; }", "function go() { parent.frames.target.lead(); }"
	const link = "function go() { const a = parent.frames.target.document.createElement('a'); a.href = `javascript:top.told('plain')`; parent.frames.target.document.body.append(a); a.click(); }"
	for _, c := range []struct{ name, source, by, target, in, go_, want string }{
		{"nobody asks", "", "", "", "", give, "plain"},
		{"both", trust, "source", trust, "target", give, "source"},
		{"the giver", trust, "source", "", "", give, "source"},
		{"the giver without a policy", trust, "", "", "", give, ""},
		{"the frame", "", "", trust, "target", give, "plain"},
		{"the frame's own script", "", "", trust, "target", ask, "target"},
		{"the frame's own link", trust, "source", trust, "target", link, "target"},
		{"no scripts in the text of the giver", "script-src 'nonce-a'", "", "", "", "", ""},
		{"nor in that of the frame", "", "", "script-src 'none'", "", give, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := frame("source", c.source, c.by, c.go_)
			if strings.Contains(c.source, "nonce") {
				src = strings.Replace(frame("source", c.source, "", give), "<script>", "<script nonce=a>", 1)
			}
			p := loadHTML(t, `<!doctype html><script>var got = ""; function told(s) { got = s; }</script>`+frame("target", c.target, c.in, own)+src)
			eval(t, p, `frames.source.go(); ""`)
			ticked(p, 300*time.Millisecond, func() bool { return eval(t, p, `got`) != "" })
			if got := eval(t, p, `got`); got != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}
