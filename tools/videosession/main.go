// videosession has a page treat <video> as the player of a large video site
// does in a long session, and shows what it says in Gomium and in Chrome.
//
//	go run ./tools/videosession -chromium DIR                 # serve the page, for any browser
//	go run ./tools/videosession -chromium DIR -in gomium      # play it in Gomium's window without a screen
//	go run ./tools/videosession -chromium DIR -in chrome
//
// DIR is Chromium's src, whose test videos it plays. page.html takes ?kind=mp4 for H.264 and
// AAC, only=quality,jumps for some of what session.js tries, minutes= and
// speed= for the long part. The Mac's version is to be opened by hand in Gomium
// on the Mac: http://ADDR/?kind=mp4&agent=mac, with -addr where the Mac reaches it.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/apps/gomium/gomiumgio"
	"godeep/pkg/panel"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/fetch"
)

//go:embed page.html
var page []byte

//go:embed session.js
var session []byte

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "where to serve")
	media := flag.String("chromium", "", "Chromium's src")
	in := flag.String("in", "", "gomium or chrome; empty: only serve")
	query := flag.String("q", "", "the page's parameters, such as only=jumps&kind=mp4")
	program := flag.String("chrome", `C:\Program Files\Google\Chrome\Application\chrome.exe`, "Chrome's program")
	limit := flag.Duration("limit", 20*time.Minute, "how long the page may take")
	flag.Parse()
	if *media == "" {
		log.Fatal("-chromium is missing")
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	done := make(chan string, 1)
	srv := &http.Server{Handler: serve(*media, done), ReadHeaderTimeout: 10 * time.Second}
	go func() { log.Fatal(srv.Serve(l)) }()
	target := "http://" + l.Addr().String() + "/?agent=" + *in + "&" + *query
	fmt.Fprintln(os.Stderr, target)
	ctx, cancel := context.WithTimeout(context.Background(), *limit)
	defer cancel()
	switch *in {
	case "":
		for r := range done {
			fmt.Print(r, "\n")
		}
	case "gomium":
		err = inGomium(ctx, target, done)
	case "chrome":
		err = inChrome(ctx, *program, target, done)
	default:
		err = errors.New("-in is gomium or chrome")
	}
	if err != nil {
		log.Fatal(err)
	}
}

// serve has the page, and the media in several ways: as it is, slow, cut off
// in the middle, refused, and with the connection closed at once.
func serve(dir string, done chan<- string) http.Handler {
	mux := http.NewServeMux()
	give := func(typ string, b []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", typ)
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /{$}", give("text/html; charset=utf-8", page))
	mux.HandleFunc("GET /session.js", give("text/javascript; charset=utf-8", session))
	file := func(w http.ResponseWriter, r *http.Request) []byte {
		b, err := read(dir, r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return nil
		}
		return b
	}
	mux.HandleFunc("GET /media/{name}", func(w http.ResponseWriter, r *http.Request) {
		if b := file(w, r); b != nil {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Cache-Control", "no-store")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
		}
	})
	// rest is what a Range header without an end asks for.
	rest := func(w http.ResponseWriter, r *http.Request) []byte {
		b := file(w, r)
		from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-"))
		if b == nil || from < 0 || from >= len(b) {
			return nil
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(b)-1, len(b)))
		w.Header().Set("Content-Length", strconv.Itoa(len(b)-from))
		w.WriteHeader(http.StatusPartialContent)
		return b[from:]
	}
	mux.HandleFunc("GET /slow/{rate}/{name}", func(w http.ResponseWriter, r *http.Request) {
		rate, _ := strconv.Atoi(r.PathValue("rate")) // KB/s
		for b := rest(w, r); len(b) > 0; time.Sleep(100 * time.Millisecond) {
			n := min(len(b), max(rate*100, 100))
			if _, err := w.Write(b[:n]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			b = b[n:]
		}
	})
	mux.HandleFunc("GET /cut/{name}", func(w http.ResponseWriter, r *http.Request) {
		if b := rest(w, r); b != nil {
			_, _ = w.Write(b[:len(b)/2])
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
			panic(http.ErrAbortHandler)
		}
	})
	mux.HandleFunc("GET /refuse/{name}", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "busy", http.StatusServiceUnavailable) })
	mux.HandleFunc("GET /close/{name}", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	mux.HandleFunc("POST /say", func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format("15:04:05"), b)
	})
	mux.HandleFunc("POST /report", func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		done <- string(b)
	})
	return mux
}

func read(dir, name string) ([]byte, error) {
	if name != filepath.Base(name) {
		return nil, os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(dir, "media/test/data", name))
	if err != nil {
		kind := strings.TrimPrefix(filepath.Ext(name), ".")
		b, err = os.ReadFile(filepath.Join(dir, "third_party/blink/web_tests/external/wpt/media-source", kind, name))
	}
	return b, err
}

func inChrome(ctx context.Context, program, target string, done <-chan string) error {
	profile, err := os.MkdirTemp("", "videosession")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)
	cmd := exec.CommandContext(ctx, program, "--headless=new", "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check", "--mute-audio",
		"--autoplay-policy=no-user-gesture-required", "--disable-background-networking", "--disable-component-update", "--disable-sync", "--remote-debugging-port=0",
		"--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--window-size=1100,800", target)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	return wait(ctx, done)
}

func wait(ctx context.Context, done <-chan string) error {
	select {
	case r := <-done:
		fmt.Print(r)
		return nil
	case <-ctx.Done():
		return errors.New("the page never ended")
	}
}

func inGomium(ctx context.Context, target string, done <-chan string) error {
	at, err := url.Parse(target)
	if err != nil {
		return err
	}
	f := &fetch.Fetcher{Cookies: cookies.NewCookieJar(), UserAgent: fetch.ResolveUserAgent("chrome"),
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != at.Host {
				return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
		}}
	th := panel.Theme(color.NRGBA{R: 0x2b, G: 0x2d, B: 0x31, A: 255}, color.NRGBA{G: 0xbc, B: 0xd7, A: 255}, color.NRGBA{G: 0xbc, B: 0xd7, A: 255}, nil, nil)
	win := gomiumgio.New(th, gomiumgio.Options{FreeSound: true, Fetcher: f, Close: func() {}}, target)
	var router input.Router
	var ops op.Ops
	for ctx.Err() == nil {
		select {
		case r := <-done:
			fmt.Print(r)
			return nil
		default:
		}
		now := time.Now()
		ops.Reset()
		win.Frame(layout.Context{Ops: &ops, Now: now, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1100, 800))})
		router.Frame(&ops)
		time.Sleep(time.Until(now.Add(time.Second / 60)))
	}
	return errors.New("the page never ended")
}
