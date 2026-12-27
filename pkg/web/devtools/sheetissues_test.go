package devtools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSheetIssues: @property rules that say something wrong and @import rules that come
// too late make the issues that Chromium 162 has for them, once the tools read the sheets.
func TestSheetIssues(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Sheets</title><link rel=stylesheet href=/a.css>
<style>@property --in-page { syntax: "<nothing>"; inherits: true; initial-value: 1px }
  @property one { syntax: "*"; inherits: true }</style><style>  p { color: red }
@import "/late.css";</style><iframe src=/frame></iframe><p>text</p>
<script>async function ask() {
	const s = document.createElement("style");
	s.textContent = "\n@property --by-script { syntax: '*' }";
	document.head.append(s);
	await new Promise((f) => setTimeout(f, 300));
}</script>`)
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Frame</title><style>@property --framed { inherits: false; initial-value: 1px }</style>`)
		case "/a.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `@charset "utf-8"; @layer a, b;
@import "/first.css";
@layer c;
@import url(/second.css) print;
@property --good { syntax: "<length>"; inherits: true; initial-value: 1px }
@property --any { syntax: "*"; inherits: false }
@import url("/third.css") screen;
@property --no-syntax { inherits: true; initial-value: 1px }
@property --bad-syntax { syntax: "<unknown>"; inherits: true; initial-value: 1px }
@property --plain-syntax { syntax: length; inherits: true; initial-value: 1px }
@property --no-inherits { syntax: "<length>"; initial-value: 1px }
@property --bad-inherits { syntax: "<length>"; inherits: maybe; initial-value: 1px }
@property --no-initial { syntax: "<length>"; inherits: true }
@property --bad-initial { syntax: "<length>"; inherits: true;   initial-value:  red  }
@property --relative { syntax: "<length>"; inherits: true; initial-value: 2em }
/* ä 😀 */ @property --twice { syntax: "<length>"; syntax: "<other>"; inherits: true; initial-value: 1px }
@property --nothing {}
@property --all { syntax: "<x>"; inherits: x; initial-value: x }
@property noname { syntax: "*"; inherits: true }
@property -- { syntax: "*"; inherits: true }
@property --more words { syntax: "*"; inherits: true }
@property { syntax: "*"; inherits: true }
@media print { @property --in-media { syntax: "*" } @import "/fourth.css"; }
@media screen { p { color: red } }
@import '/fifth.css';
@import /*c*/ "/sixth.css" layer(x);
@import nothing;
p { @import "/seventh.css"; color: red }
`)
		case "/first.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `b { color: red } @import "/x.css"; @property --imported { syntax: "*" }`)
		case "/second.css", "/late.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `b { color: red }`)
		default:
			http.NotFound(w, r)
		}
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	issuesLike(t, "sheetissues.txt", s.URL+"/", "ask()", "", strings.NewReplacer(s.URL, "SITE"))
}
