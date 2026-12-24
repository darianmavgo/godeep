package gomiumgio

import (
	"context"
	"errors"
	"image"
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
		{name: "video avi", ct: "video/x-msvideo", want: true},
		{name: "attachment video", ct: "video/mp4", cd: "attachment", want: true},
		{name: "audio mp3", ct: "audio/mpeg", want: false}, // it plays in the tab
		{name: "video mp4", ct: "video/mp4", want: false},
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
		if got := isDownloadResponse(tc.ct, tc.cd, nil); got != tc.want {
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

func TestGomiumDownloadsAndViewersIntegration(t *testing.T) {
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

	// 3. Text and JSON are Chromium's text document: one <pre>, nothing run.
	for path, want := range map[string]string{
		"/api/data":    `{"status":"ok","items":[1,2,3],"flag":true,"empty":null}`,
		"/raw/main.go": "package main\n\nfunc main() { _ = \"<div>hi</div>\" }\n",
	} {
		tab.navigate(srv.URL+path, true)
		settle(t, win)
		if tab.err != nil || tab.web.page == nil {
			t.Fatalf("%s: page=%v err=%v", path, tab.web.page, tab.err)
		}
		pre := tab.web.page.Doc.First("pre")
		if pre == nil {
			t.Fatalf("%s: no <pre>", path)
		}
		if got := pre.TextContent(); got != want {
			t.Errorf("%s shows %q, want %q", path, got, want)
		}
	}
}
