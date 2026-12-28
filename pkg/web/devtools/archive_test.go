package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestArchive compares the file of Page.captureSnapshot with Chromium's, which
// DEVTOOLS_CHROMIUM=the path of a Chromium has written anew.
func TestArchive(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82"
	files := map[string][2]string{
		"/": {"text/html; charset=utf-8", `<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01//EN" "http://www.w3.org/TR/html4/strict.dtd">
<html onclick="a()"><head><meta charset="utf-8"><title>Größe = a very long title that has to be broken as it is much longer than a line may be</title>
<meta http-equiv="Content-Security-Policy" content="object-src 'none'"><meta name="b" content="c">
<style>p { color: red; background: url(in.png) } @media screen { i { background-image: url("/media.png") } } @keyframes k { from { top: 0 } }</style>
<link rel="stylesheet" href="s/one.css" integrity=""><link rel="stylesheet" href="/none.css"><link rel="icon" href="data:,">
<script>var x = 1</script></head>
<body background="back.png" onload="b()"><!-- a comment --><noscript>No</noscript>
<p style="background: url(style.png)">Text &amp; “more”&nbsp;<i>i</i>   
</p><a href="/there?a=1&amp;b=2#c" ping="/ping" target="_blank">A</a><a href=" javascript:void 0">B</a>
<img src="pic.png" srcset="pic.png 1x" sizes="1px" alt="a &lt; b"><img src="pic.png"><img src="gone.png"><picture><source srcset="two.png"><img src="pic.png"></picture>
<input type="hidden" value="h"><input value="v"><textarea>
 T</textarea><div hidden>Hidden</div><video poster="p.png"></video>
<div id="host"></div><template><b>T</b></template><form action="/send"><button formaction="other">Go</button></form>
<iframe src="/frame"></iframe><iframe srcdoc="<p>Doc</p>"></iframe><iframe></iframe>
<svg><a href="/svg"><text>S</text></a></svg><blockquote cite="q">Q</blockquote>
<script>
document.styleSheets[0].insertRule("b { color: blue }", 0);
document.getElementById("host").attachShadow({mode: "open", delegatesFocus: true}).innerHTML = "<style>u { color: green }</style><u>Shadow</u><slot></slot>";
document.querySelector("input[value=v]").value = "changed";
</script></body></html>`},
		"/s/one.css": {"text/css", "@import 'two.css';\n/* gone */ h1 { background: url(css.png); content: \"ü\" }"},
		"/s/two.css": {"text/css", "h2 { color: #123456 }"},
		"/frame":     {"text/html; charset=windows-1252", "<title>Frame</title><img src=pic.png><img src=own.png><p>\xe4 &#9731;</p>"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[r.URL.Path]
		if strings.HasSuffix(r.URL.Path, ".png") && r.URL.Path != "/gone.png" {
			f, ok = [2]string{"image/png", png}, true
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", f[0])
		_, _ = io.WriteString(w, f[1])
	}))
	defer server.Close()
	at := server.URL + "/"

	say := func(c asker) string {
		c.run("0")
		msgs := c.do("Page.captureSnapshot", `{}`)
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.Contains(strings.Join(msgs, ""), "Saved by Blink"); {
			msgs = append(msgs, c.run("0")...)
		}
		for _, m := range msgs {
			var a struct{ Result struct{ Data string } }
			if err := json.Unmarshal([]byte(m), &a); err == nil && a.Result.Data != "" {
				return readArchive(t, a.Result.Data, at)
			}
		}
		t.Fatalf("no file: %.300q", msgs)
		return ""
	}
	file := filepath.Join("testdata", "archive.txt")
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		c := newChromium(t, path, at)
		time.Sleep(time.Second)
		if err := os.WriteFile(file, []byte(say(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if d := lineDiff(say(newOwn(t, at)), strings.ReplaceAll(string(want), "\r\n", "\n")); d != "" {
		t.Error(d)
	}
	o := newOwn(t, at)
	if m := strings.Join(o.do("Page.captureSnapshot", `{"format":"foo"}`), ""); !strings.Contains(m, `"code":-32000,"message":"Unsupported snapshot format"`) {
		t.Error(m)
	}
}

// readArchive is an archive as text, read as a mail is, with names for what is new in each.
func readArchive(t *testing.T, data, at string) string {
	for _, l := range strings.Split(data, "\r\n") {
		if len(l) > 78 && !strings.Contains(l, ": ") && !strings.Contains(l, "boundary=") {
			t.Errorf("a line of %d: %s", len(l), l)
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	subject, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if _, wrong := http.ParseTime(m.Header.Get("Date")); err != nil || wrong != nil {
		t.Errorf("%v, %v", err, wrong)
	}
	kind, of, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(data, "\r\nDate: ")
	fmt.Fprintf(&b, "%s\nSubject %s\n%s %s %s\n", strings.ReplaceAll(head, "\r\n", "\n"), subject, m.Header.Get("MIME-Version"), kind, of["type"])
	for r := multipart.NewReader(m.Body, of["boundary"]); ; {
		p, err := r.NextRawPart()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		how := p.Header.Get("Content-Transfer-Encoding")
		fmt.Fprintf(&b, "=== %s | %s | %s | %s\n", p.Header.Get("Content-Type"), p.Header.Get("Content-ID"), how, p.Header.Get("Content-Location"))
		in := io.Reader(p)
		if how == "quoted-printable" {
			in = quotedprintable.NewReader(p)
		}
		body, err := io.ReadAll(in)
		if err != nil {
			t.Error(err)
		}
		b.WriteString(strings.ReplaceAll(strings.ToValidUTF8(string(body), "?"), "\r\n", "\n") + "\n")
	}
	names := map[string]string{}
	return regexp.MustCompile(`(frame|css)-[0-9A-Fa-fx-]+@`).ReplaceAllStringFunc(strings.ReplaceAll(b.String(), at, "http://site/"), func(s string) string {
		if names[s] == "" {
			kind, _, _ := strings.Cut(s, "-")
			names[s] = fmt.Sprintf("%s-%d@", kind, len(names)+1)
		}
		return names[s]
	})
}
