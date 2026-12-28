package gomiumgio

import (
	"context"
	"errors"
	"image"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/darianmavgo/gomium/web/fetch"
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
	if got := downloadFilename(`attachment; filename="release-v1.2.zip"`, "", "https://example.com/dl", "application/zip"); got != "release-v1.2.zip" {
		t.Errorf("Content-Disposition filename = %q, want %q", got, "release-v1.2.zip")
	}
	if got := downloadFilename("", "", "https://example.com/files/my%20report.pdf?dl=1", "application/pdf"); got != "my report.pdf" {
		t.Errorf("URL fallback filename = %q, want %q", got, "my report.pdf")
	}
	for _, c := range []struct{ address, name, kind, want string }{ // as Chromium 162 names them
		{"/report", "", "text/csv; charset=utf-8", "report.csv"}, {"/a", "", "application/zip", "a.zip"}, {"/a.dat", "", "application/zip", "a.dat"},
		{"/a", "", "application/octet-stream", "a"}, {"/a", "mine", "application/octet-stream", "mine"}, {"/a", "mine", "application/zip", "mine.zip"},
	} {
		if got := downloadFilename("", c.name, "https://example.com"+c.address, c.kind); got != c.want {
			t.Errorf("%s %q of type %s is saved as %s, want %s", c.address, c.name, c.kind, got, c.want)
		}
	}
	if got := downloadFilename("", "", "https://example.com/", "application/gzip"); got != "download.gz" {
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

	// 1. Trigger a file download: current tab must NOT be blanked out, the list must appear.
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
	loads := &win.loads
	if len(loads.rows) != 1 || !loads.peek || loads.rows[0].name() != "bundle.zip" || loads.rows[0].status(nil, time.Now()) != "21 B • Done" {
		t.Fatalf("the list has %d files", len(loads.rows))
	}

	// Render a full Gio frame with the list visible, then close it.
	shot(t, win, "download-toast", image.Pt(1000, 700))
	loads.shut()

	// 2. Failed download is in the list and still preserves current tab.
	failDownload = true
	tab.navigate(srv.URL+"/fail.bin", true)
	settle(t, win)
	if tab.web.page != origPage {
		t.Fatalf("failed download replaced current tab page")
	}
	if r := loads.rows[0]; !loads.open || r.name() != "fail.bin" || r.status(nil, time.Now()) != "Something went wrong" {
		t.Errorf("a failed download: %q %q", r.name(), r.status(nil, time.Now()))
	}
	loads.shut()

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

// One file for each thing the user does; then the site is asked for more.
func TestDownloadLimits(t *testing.T) {
	const a, b = "https://a.test", "https://b.test"
	type step struct {
		site, setting string
		may, ask      bool
	}
	for name, steps := range map[string][]step{
		"asked":      {{a, "prompt", true, false}, {a, "prompt", false, true}, {b, "prompt", false, true}},
		"allowed":    {{a, "granted", true, false}, {a, "granted", true, false}, {a, "granted", true, false}, {b, "prompt", false, true}},
		"refused":    {{a, "denied", true, false}, {a, "denied", false, false}, {a, "prompt", false, false}, {a, "granted", true, false}},
		"no origin":  {{"null", "prompt", true, false}, {"null", "prompt", false, false}},
		"other site": {{a, "prompt", true, false}, {b, "denied", false, false}},
	} {
		var d downloadLimits
		for i, s := range steps {
			if may, ask := d.next(s.site, s.setting); may != s.may || ask != s.ask {
				t.Errorf("%s, %d: may %v, ask %v", name, i+1, may, ask)
			}
		}
	}
	var d downloadLimits
	prompt := func(string) string { return "prompt" }
	d.next(a, "prompt")
	d.next(b, "prompt")
	d.of["https://c.test"] = downloadNone
	d.interacted(prompt)
	if may, _ := d.next(a, "prompt"); !may {
		t.Error("nothing after a click")
	}
	if may, ask := d.next("https://c.test", "prompt"); may || ask {
		t.Error("a click lets a site that was refused")
	}
	d.clear()
	for i := range downloadsAtOnce + 1 {
		if may, _ := d.next(a, "granted"); !may {
			t.Fatalf("no %d", i+1)
		}
	}
	if d.of[a] != downloadAsk {
		t.Error("never asked again")
	}
}

// Links with the attribute download save what they lead to, and leave the page.
func TestDownloadLinks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path != "/" {
			_, _ = w.Write([]byte("<p>" + r.URL.Path))
			return
		}
		_, _ = w.Write([]byte(`<title>Plants</title><a id=l href=/oak download="my/oak">oak</a><script>
			const u = URL.createObjectURL(new Blob(["a,b"], { type: "text/csv" }));
			for (const [href, name] of [[u, "table.csv"], ["/elm", ""], ["data:text/plain,x", "x.txt"]]) {
				const a = document.createElement("a"); a.href = href; a.download = name; a.click();
			}
			URL.revokeObjectURL(u);</script>`))
	}))
	defer srv.Close()
	var closed bool
	var mu sync.Mutex
	got := map[string]string{}
	opt := localOptions(&closed)
	opt.SaveDownload = func(_ context.Context, name string, data []byte) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		got[name] = string(data)
		return name, nil
	}
	files := func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(got)
	}
	win := New(theme(), opt, srv.URL)
	t.Cleanup(win.Closed)
	settle(t, win)
	tab := win.tabs[0]
	var (
		router input.Router
		ops    op.Ops
	)
	frame := func() {
		ops.Reset()
		win.Frame(layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 600))})
		router.Frame(&ops)
		time.Sleep(5 * time.Millisecond)
	}
	for end := time.Now().Add(5 * time.Second); tab.asked.shown == nil; frame() {
		if time.Now().After(end) {
			t.Fatalf("no question; saved %v", files())
		}
	}
	if len(files()) != 1 {
		t.Errorf("before the answer: %v", files())
	}
	if k := tab.asked.shown.kinds; len(k) != 1 || k[0] != automaticDownloads {
		t.Errorf("asked for %v", k)
	}
	for range 20 { // the third comes to ask too
		frame()
	}
	shot(t, win, "permission-downloads", image.Pt(900, 600))
	tab.answer("allow")
	for end := time.Now().Add(5 * time.Second); len(files()) < 3 && time.Now().Before(end); {
		frame()
	}
	if f := files(); len(f) != 3 || f["table.csv"] != "a,b" || f["elm"+extForMIME("text/html")] != "<p>/elm" || f["x.txt"] != "x" {
		t.Errorf("saved %v", f)
	}
	if tab.title() != "Plants" {
		t.Errorf("the page is %q", tab.title())
	}
	if res := tab.WebPage().Click(14, 16, nil); res.Navigate != "" {
		t.Errorf("the link goes to %s", res.Navigate)
	}
	for end := time.Now().Add(5 * time.Second); len(files()) < 4 && time.Now().Before(end); {
		frame()
	}
	if f := files(); f["my_oak"+extForMIME("text/html")] != "<p>/oak" {
		t.Errorf("saved %v", f)
	}
}
