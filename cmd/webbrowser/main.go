// Command webbrowser is the standalone cross-platform pure-Go web browser and
// local file renderer. It builds with CGO_ENABLED=0 for macOS (darwin/arm64),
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

	"godeep/programs/webbrowser"
)

func main() {
	gui := flag.Bool("gui", false, "open the Chromium-style Web Components tabbed GUI window")
	addr := flag.String("addr", "127.0.0.1:8088", "listen address for --gui mode")
	noOpen := flag.Bool("no-open", false, "do not auto-launch the desktop window in --gui mode")
	flag.Parse()

	args := flag.Args()
	if *gui || len(args) == 0 {
		ln, err := net.Listen("tcp", *addr)
		if err != nil {
			// Fall back to an ephemeral port if the default port is already in use.
			ln, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				fmt.Fprintf(os.Stderr, "webbrowser: %v\n", err)
				os.Exit(1)
			}
		}
		url := "http://" + ln.Addr().String()
		fmt.Printf("GoDeep WebBrowser GUI running at %s\n", url)
		if !*noOpen {
			openAppWindow(url)
		}
		h := webbrowser.NewHTTPHandler(os.ReadFile, webbrowser.DefaultHTTPFetch)
		if err := http.Serve(ln, h); err != nil {
			fmt.Fprintf(os.Stderr, "webbrowser: %v\n", err)
			os.Exit(1)
		}
		return
	}

	ctx := context.Background()
	for i, target := range args {
		if i > 0 {
			fmt.Println()
		}
		doc, err := webbrowser.Open(ctx, target, os.ReadFile, webbrowser.DefaultHTTPFetch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webbrowser: %s: %v\n", target, err)
			os.Exit(1)
		}
		if err := webbrowser.RenderText(os.Stdout, doc); err != nil {
			fmt.Fprintf(os.Stderr, "webbrowser: %v\n", err)
			os.Exit(1)
		}
	}
}
