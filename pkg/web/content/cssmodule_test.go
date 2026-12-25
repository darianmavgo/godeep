package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// import … with {type: "css"} gives a style sheet, whose addresses count from
// its file. All answers are Chromium 162's.
func TestCSSModules(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><b>x</b><script type=module>
				import a from "./m/a.css" with {type: "css"};
				const out = [a instanceof CSSStyleSheet, a.cssRules.length, a.href, a.ownerNode];
				document.adoptedStyleSheets = [a];
				const st = getComputedStyle(document.querySelector("b"));
				out.push(st.color, st.backgroundImage.replace(location.origin, ""));
				const m = await import("./m/a.css", {with: {type: "css"}});
				out.push(m.default === a);
				for (const [f, type] of [["m/a.css", "CSS"], ["none.css", "css"], ["js.js", "css"]])
					await import("./" + f, {with: {type}}).then(() => out.push("came"), (e) => out.push(e.message.replace(location.origin, "")));
				window.said = out.join("|");</script>`))
		case "/m/a.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write([]byte(`b{color:rgb(1,2,3);background:url(p.png)} @import "x.css"; i{color:red}`))
		case "/js.js":
			w.Header().Set("Content-Type", "text/javascript")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	evals(t, p, [][2]string{{`window.said`, `true|2|||rgb(1, 2, 3)|url("/m/p.png")|true|"CSS" is not a valid module type.|Failed to fetch dynamically imported module: /none.css|Failed to fetch dynamically imported module: /js.js`}})
}
