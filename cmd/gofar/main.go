// Command gofar is GoFar, the standalone cross-platform pure-Go web browser
// and local file renderer. It builds with CGO_ENABLED=0 for macOS (darwin/arm64),
// Windows 11 (windows/amd64, windows/arm64), and Linux (linux/amd64, linux/arm64).
//
// Run with no arguments or --gui to open the Chromium-style Web Components
// tabbed app window, or pass file paths / URLs to render them directly to stdout.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"

	"godeep/apps/gofar"
)

func main() {
	gui := flag.Bool("gui", true, "open the Chromium-style Web Components tabbed GUI window")
	textMode := flag.Bool("text", false, "render target(s) as plain text to stdout instead of opening the GUI")
	addr := flag.String("addr", "127.0.0.1:8088", "listen address for --gui mode")
	noOpen := flag.Bool("no-open", false, "do not auto-launch the desktop window in --gui mode")
	flag.Parse()

	args := flag.Args()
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
		h := gofar.NewHTTPHandler(os.ReadFile, gofar.DefaultHTTPFetch)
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
		doc, err := gofar.Open(ctx, target, os.ReadFile, gofar.DefaultHTTPFetch)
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
