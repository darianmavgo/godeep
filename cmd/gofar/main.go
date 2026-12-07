// Command gofar is GoFar, the standalone cross-platform pure-Go web browser
// and local file renderer. It builds with CGO_ENABLED=0 for macOS (darwin/arm64),
// Windows 11 (windows/amd64, windows/arm64), and Linux (linux/amd64, linux/arm64).
//
// Run with no arguments or --gui to open the Chromium-style Web Components
// tabbed app window, or pass file paths / URLs to render them directly to stdout.
package gofar

import (
	"context"
	"flag"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"os"
	"time"

	"godeep/apps/gofar"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func Main() {
	gui := flag.Bool("gui", true, "open the Chromium-style Web Components tabbed GUI window")
	textMode := flag.Bool("text", false, "render target(s) as plain text to stdout instead of opening the GUI")
	renderPNG := flag.String("render-png", "", "render the first target to a 1280x960 PNG file and exit")
	addr := flag.String("addr", "127.0.0.1:8088", "listen address for --gui mode")
	noOpen := flag.Bool("no-open", false, "do not auto-launch the desktop window in --gui mode")
	noCache := flag.Bool("no-cache", false, "fetch without godeep.db's HTTP cache")
	flag.Parse()
	fetch := hostFetch(*noCache)

	args := flag.Args()
	if *renderPNG != "" && len(args) > 0 {
		doc, err := gofar.Open(context.Background(), args[0], os.ReadFile, fetch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		img, err := gofar.RenderToRGBA(doc, 1280, 960, 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		f, err := os.Create(*renderPNG)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		f.Close()
		fmt.Printf("rendered %s -> %s\n", args[0], *renderPNG)
		return
	}
	if !*textMode && *gui {
		ln, err := net.Listen("tcp", *addr)
		if err != nil {
			// Fall back to an ephemeral port if the default port is already in use.
			ln, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
				os.Exit(1)
			}
		}
		url := "http://" + ln.Addr().String()
		fmt.Printf("GoFar running at %s\n", url)
		if !*noOpen {
			openAppWindow(url)
		}
		h := gofar.NewHTTPHandler(os.ReadFile, fetch)
		if err := http.Serve(ln, h); err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		return
	}

	ctx := context.Background()
	for i, target := range args {
		if i > 0 {
			fmt.Println()
		}
		doc, err := gofar.Open(ctx, target, os.ReadFile, fetch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %s: %v\n", target, err)
			os.Exit(1)
		}
		if err := gofar.RenderText(os.Stdout, doc); err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
	}
}

// hostFetch fetches through the cache table of this host's godeep.db
// (hostdir.UserData), shared with godeep-hosted; without a data
// directory, or with -no-cache, it fetches directly.
func hostFetch(noCache bool) func(ctx context.Context, u string) ([]byte, error) {
	if noCache {
		return gofar.DefaultHTTPFetch
	}
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return gofar.DefaultHTTPFetch
	}
	return gofar.CachedFetch(settings.Open(vol), &http.Client{Timeout: 20 * time.Second}, "GoFar/0.1", 16<<20)
}
