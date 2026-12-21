package gofargio

import (
	"context"
	"errors"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"godeep/pkg/web/fetch"
)

func TestIsDownloadResponse(t *testing.T) {
	cases := []struct {
		name string
		ct   string
		cd   string
		want bool
	}{
		{name: "attachment html", ct: "text/html; charset=utf-8", cd: `attachment; filename="page.html"`, want: true},
		{name: "attachment plain", ct: "text/plain", cd: "attachment", want: true},
		{name: "inline zip", ct: "application/zip", cd: "inline", want: true},
		{name: "gzip", ct: "application/gzip", want: true},
		{name: "tar", ct: "application/x-tar", want: true},
		{name: "pdf", ct: "application/pdf", want: true},
		{name: "octet-stream", ct: "application/octet-stream", want: true},
		{name: "audio mp3", ct: "audio/mpeg", want: true},
		{name: "video mp4", ct: "video/mp4", want: true},
		{name: "html", ct: "text/html; charset=utf-8", want: false},
		{name: "css", ct: "text/css", want: false},
		{name: "js", ct: "application/javascript", want: false},
		{name: "json", ct: "application/json; charset=utf-8", want: false},
		{name: "plus json", ct: "application/vnd.api+json", want: false},
		{name: "xml", ct: "text/xml", want: false},
		{name: "plain text", ct: "text/plain; charset=utf-8", want: false},
		{name: "markdown", ct: "text/markdown", want: false},
		{name: "go source", ct: "text/x-go", want: false},
		{name: "png image", ct: "image/png", want: false},
		{name: "jpeg image", ct: "image/jpeg", want: false},
		{name: "empty", ct: "", want: false},
	}
	for _, tc := range cases {
		if got := isDownloadResponse(tc.ct, tc.cd, "https://example.com/item"); got != tc.want {
			t.Errorf("%s: isDownloadResponse(%q, %q) = %v, want %v", tc.name, tc.ct, tc.cd, got, tc.want)
		}
	}
}

func TestDownloadFilenameAndSanitization(t *testing.T) {
	if got := downloadFilename(`attachment; filename="release-v1.2.zip"`, "https://example.com/dl", "application/zip"); got != "release-v1.2.zip" {
		t.Errorf("Content-Disposition filename = %q, want %q", got, "release-v1.2.zip")
	}
	if got := downloadFilename("", "https://example.com/files/my%20report.pdf?dl=1", "application/pdf"); got != "my report.pdf" {
		t.Errorf("URL fallback filename = %q, want %q", got, "my report.pdf")
	}
	if got := downloadFilename("", "https://example.com/", "application/gzip"); got != "download.gz" {
		t.Errorf("MIME fallback filename = %q, want %q", got, "download.gz")
	}

	sanitizeCases := []struct {
		in   string
		want string
	}{
		{"../../etc/passwd", "passwd"},
		{`C:\Users\alice\archive.tar.gz`, "archive.tar.gz"},
		{"bad:name*with?chars<>.zip", "bad_name_with_chars__.zip"},
		{"ctrl\r\n\x00file.bin", "ctrlfile.bin"},
		{"...", "download"},
		{"   ", "download"},
		{"normal_file-1.pdf", "normal_file-1.pdf"},
	}
	for _, tc := range sanitizeCases {
		if got := SanitizeDownloadFilename(tc.in); got != tc.want {
			t.Errorf("SanitizeDownloadFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestJSONViewerRenderingAndEscaping(t *testing.T) {
	raw := []byte(`{"name":"<script>alert(1)</script>","count":42,"active":true,"disabled":false,"meta":null}`)
	htmlDoc := renderJSONViewerHTML("https://api.example.com/v1/user.json", "application/json", raw)

	for _, want := range []string{
		`class="badge">JSON</span>`,
		`class="ln">1</span>`,
		`class="jk">&#34;name&#34;</span>`,
		`class="js">&#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;</span>`,
		`class="jn">42</span>`,
		`class="jb">true</span>`,
		`class="jb">false</span>`,
		`class="jl">null</span>`,
	} {
		if !strings.Contains(htmlDoc, want) {
			t.Errorf("renderJSONViewerHTML missing %q", want)
		}
	}
	if strings.Contains(htmlDoc, "<script>alert(1)</script>") {
		t.Fatalf("renderJSONViewerHTML failed to escape raw <script> tag")
	}

	// Malformed JSON should fall back safely to the escaped raw viewer.
	bad := renderJSONViewerHTML("https://api.example.com/broken.json", "application/json", []byte(`{bad <b>json</b>`))
	if !strings.Contains(bad, "&lt;b&gt;json&lt;/b&gt;") {
		t.Errorf("malformed JSON fallback did not escape HTML: %s", bad)
	}
}

func TestCodeViewerRenderingAndEscaping(t *testing.T) {
	for _, ct := range []string{
		"text/plain",
		"text/markdown",
		"text/x-go",
		"application/javascript",
		"text/css",
		"text/xml",
	} {
		if !isCodeOrTextContent(ct, "") {
			t.Errorf("expected isCodeOrTextContent(%q) = true", ct)
		}
	}
	if isCodeOrTextContent("text/html", "") {
		t.Errorf("expected isCodeOrTextContent(text/html) = false")
	}

	src := "package main\n\nconst tpl = \"<html>&\" // ok\n"
	htmlDoc := renderCodeViewerHTML("https://raw.githubusercontent.com/org/repo/main/main.go", "text/x-go", []byte(src))
	for _, want := range []string{
		`class="badge">GO</span>`,
		`class="ln">1</span>`,
		`class="ln">3</span>`,
		`&lt;html&gt;&amp;`,
	} {
		if !strings.Contains(htmlDoc, want) {
			t.Errorf("renderCodeViewerHTML missing %q", want)
		}
	}
	if strings.Contains(htmlDoc, `"<html>&"`) {
		t.Fatalf("renderCodeViewerHTML left unescaped HTML in source")
	}
}

func TestGoFarDownloadsAndViewersIntegration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Portal</title></head><body><h1>Welcome</h1></body></html>`))
		case "/archive.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="bundle.zip"`)
			_, _ = w.Write([]byte("PK\x03\x04dummy-zip-payload"))
		case "/fail.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0xde, 0xad, 0xbe, 0xef})
		case "/api/data":
			w.Header().Set("Content-Type", "application/vnd.api+json; charset=utf-8")
			_, _ = w.Write([]byte(`{"status":"ok","items":[1,2,3],"flag":true,"empty":null}`))
		case "/raw/main.go":
			w.Header().Set("Content-Type", "text/x-go; charset=utf-8")
			_, _ = w.Write([]byte("package main\n\nfunc main() { _ = \"<div>hi</div>\" }\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var (
		closed       bool
		savedName    string
		savedData    []byte
		failDownload bool
	)
	opts := localOptions(&closed)
	opts.Fetcher = &fetch.Fetcher{Client: fetch.New().Client}
	opts.SaveDownload = func(ctx context.Context, filename string, data []byte) (string, error) {
		if failDownload {
			return "", errors.New("disk full")
		}
		savedName = filename
		savedData = append([]byte(nil), data...)
		return "/Volumes/GODEEPDATA/Downloads/" + filename, nil
	}

	win := New(theme(), opts, srv.URL+"/")
	t.Cleanup(win.Closed)
	settle(t, win)
	tab := win.tab()

	if tab.web.page == nil || tab.title() != "Portal" {
		t.Fatalf("expected initial HTML page 'Portal', got page=%v title=%q err=%v", tab.web.page, tab.title(), tab.err)
	}
	origPage := tab.web.page

	// 1. Trigger a file download: current tab must NOT be blanked out, toast must appear.
	tab.navigate(srv.URL+"/archive.zip", true)
	settle(t, win)

	if tab.web.page != origPage {
		t.Fatalf("download replaced/blanked current tab page")
	}
	if tab.bar.Text() != srv.URL+"/" {
		t.Errorf("address bar after download = %q, want %q", tab.bar.Text(), srv.URL+"/")
	}
	if savedName != "bundle.zip" || string(savedData) != "PK\x03\x04dummy-zip-payload" {
		t.Errorf("saved download = (%q, %q), unexpected", savedName, string(savedData))
	}
	wantToast := "Saved bundle.zip (21 B) -> /Volumes/GODEEPDATA/Downloads/bundle.zip"
	if got := tab.DownloadToastMessage(); got != wantToast {
		t.Errorf("DownloadToastMessage() = %q, want %q", got, wantToast)
	}

	// Render a full Gio frame with the toast visible, then dismiss it.
	shot(t, win, "download-toast", image.Pt(1000, 700))
	tab.DismissDownloadToast()
	if got := tab.DownloadToastMessage(); got != "" {
		t.Errorf("expected empty toast after dismiss, got %q", got)
	}

	// 2. Failed download shows error toast and still preserves current tab.
	failDownload = true
	tab.navigate(srv.URL+"/fail.bin", true)
	settle(t, win)
	if tab.web.page != origPage {
		t.Fatalf("failed download replaced current tab page")
	}
	if got := tab.DownloadToastMessage(); !strings.Contains(got, "Download failed (fail.bin): disk full") {
		t.Errorf("failed download toast = %q", got)
	}
	tab.DismissDownloadToast()

	// 3. Pretty JSON viewer (+json MIME type).
	tab.navigate(srv.URL+"/api/data", true)
	settle(t, win)
	if tab.web.page == nil {
		t.Fatalf("expected JSON response to render as content.Page, got err=%v doc=%v", tab.err, tab.doc)
	}
	if !strings.Contains(tab.web.page.Title, "JSON") {
		t.Errorf("JSON viewer title = %q, want JSON", tab.web.page.Title)
	}
	jsonImg := tab.PaintWebViewport(image.Pt(900, 600), 1)
	if !hasNRGBAColor(jsonImg, color.NRGBA{0x18, 0x1a, 0x1f, 0xff}) {
		t.Errorf("JSON viewer viewport missing dark background #181a1f")
	}
	if n := countDistinctColors(jsonImg); n < 4 {
		t.Errorf("expected syntax-colored JSON viewport, got only %d distinct colors", n)
	}

	// 4. Source-code viewer (text/x-go containing HTML-like string literal).
	tab.navigate(srv.URL+"/raw/main.go", true)
	settle(t, win)
	if tab.web.page == nil {
		t.Fatalf("expected text/x-go response to render as content.Page, got err=%v", tab.err)
	}
	if !strings.Contains(tab.web.page.Title, "GO") {
		t.Errorf("code viewer title = %q, want GO", tab.web.page.Title)
	}
	codeImg := tab.PaintWebViewport(image.Pt(900, 600), 1)
	if !hasNRGBAColor(codeImg, color.NRGBA{0x18, 0x1a, 0x1f, 0xff}) {
		t.Errorf("code viewer viewport missing dark background #181a1f")
	}
}
