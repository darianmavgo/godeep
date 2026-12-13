package gofar

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestParseCLIArgs(t *testing.T) {
	opts, err := ParseCLIArgs([]string{
		"-X", "post",
		"-H", "Accept: application/json",
		"-H", "X-One: 1",
		"-d", `{"hello":"world"}`,
		"-i", "-v", "-r", "--no-cache",
		"--impersonate=firefox",
		"example.com/api",
		"--timeout", "15",
	})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Method != "POST" || len(opts.Headers) != 2 || opts.Body != `{"hello":"world"}` {
		t.Fatalf("opts = %+v", opts)
	}
	if !opts.Include || !opts.Verbose || !opts.Raw || !opts.NoCache || opts.Impersonate != "firefox" {
		t.Fatalf("flags = %+v", opts)
	}
	if len(opts.Targets) != 1 || opts.Targets[0] != "example.com/api" {
		t.Fatalf("targets = %v", opts.Targets)
	}
	if !opts.WantsCLI() {
		t.Fatal("WantsCLI should be true")
	}

	if _, err := ParseCLIArgs([]string{"-H", "malformed"}); err == nil {
		t.Fatal("expected error for malformed header")
	}
	if _, err := ParseCLIArgs([]string{"--impersonate", "unknown"}); err == nil {
		t.Fatal("expected error for unknown impersonate profile")
	}
	if _, err := ParseCLIArgs([]string{"--does-not-exist"}); err == nil {
		t.Fatal("expected error for unknown flag")
	}
}

func TestCachedReqFetchAndDial(t *testing.T) {
	var hits, notMod atomic.Int64
	var seenUA atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/cached", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		seenUA.Store(r.UserAgent())
		w.Header().Set("Cache-Control", "max-age=600")
		fmt.Fprint(w, "cached ok")
	})
	mux.HandleFunc("/reval", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"e1"`)
		if r.Header.Get("If-None-Match") == `"e1"` {
			notMod.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fmt.Fprint(w, "reval ok")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var dialCalls atomic.Int64
	st := settings.Open(memfs.New("GODEEPDATA"))
	ro := RequestOptions{
		Impersonate: "chrome",
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialCalls.Add(1)
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	fetch := CachedReqFetch(st, NewReqClient(ro), ro)
	ctx := context.Background()

	b1, err := fetch(ctx, srv.URL+"/cached")
	if err != nil || string(b1) != "cached ok" {
		t.Fatalf("first fetch = %q %v", b1, err)
	}
	b2, err := fetch(ctx, srv.URL+"/cached")
	if err != nil || string(b2) != "cached ok" {
		t.Fatalf("second fetch = %q %v", b2, err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit for cached URL, got %d", hits.Load())
	}
	if dialCalls.Load() == 0 {
		t.Fatal("expected custom Dial to be used")
	}
	if ua, _ := seenUA.Load().(string); !strings.Contains(ua, "Chrome/") {
		t.Fatalf("expected Chrome impersonated User-Agent, got %q", ua)
	}

	r1, err := fetch(ctx, srv.URL+"/reval")
	if err != nil || string(r1) != "reval ok" {
		t.Fatalf("reval 1 = %q %v", r1, err)
	}
	r2, err := fetch(ctx, srv.URL+"/reval")
	if err != nil || string(r2) != "reval ok" {
		t.Fatalf("reval 2 = %q %v", r2, err)
	}
	if notMod.Load() != 1 {
		t.Fatalf("expected 1 304 revalidation, got %d", notMod.Load())
	}
}

func TestRunCLIMethodsAndModes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-GoFar-Test", "ok")
		fmt.Fprint(w, `<!doctype html><html><head><title>GoFar Test</title></head><body><h1>Hello Req</h1><p>Visit <a href="/next">Next Page</a></p></body></html>`)
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "%s|%s|%s", r.Method, r.Header.Get("X-Custom"), string(b))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx := context.Background()

	// 1. Default HTML text render
	opts, err := ParseCLIArgs([]string{srv.URL + "/page"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunCLI(ctx, opts, CLIEnv{Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Hello Req") {
		t.Fatalf("text render = %q", out.String())
	}

	// 2. --links extraction
	opts, _ = ParseCLIArgs([]string{"--links", srv.URL + "/page"})
	out.Reset()
	if err := RunCLI(ctx, opts, CLIEnv{Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), srv.URL+"/next") || !strings.Contains(out.String(), "Next Page") {
		t.Fatalf("links = %q", out.String())
	}

	// 3. POST + custom header + raw + include + verbose dump + output file
	opts, err = ParseCLIArgs([]string{
		"-X", "POST",
		"-H", "X-Custom: neon",
		"-d", "payload-123",
		"-i", "-r", "-v",
		"-o", "out.txt",
		srv.URL + "/echo",
	})
	if err != nil {
		t.Fatal(err)
	}
	var errBuf bytes.Buffer
	var savedPath string
	var savedData []byte
	if err := RunCLI(ctx, opts, CLIEnv{
		Out: &out,
		Err: &errBuf,
		WriteFile: func(p string, d []byte) error {
			savedPath = p
			savedData = append([]byte(nil), d...)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if savedPath != "out.txt" || !strings.Contains(string(savedData), "POST|neon|payload-123") || !strings.Contains(string(savedData), "200 OK") {
		t.Fatalf("saved(%q) = %q", savedPath, string(savedData))
	}
	if !strings.Contains(errBuf.String(), "POST /echo") {
		t.Fatalf("expected imroc/req verbose dump on stderr, got %q", errBuf.String())
	}

	// 4. HEAD request prints headers
	opts, _ = ParseCLIArgs([]string{"-X", "HEAD", srv.URL + "/page"})
	out.Reset()
	if err := RunCLI(ctx, opts, CLIEnv{Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "X-Gofar-Test: ok") {
		t.Fatalf("HEAD output = %q", out.String())
	}
}
