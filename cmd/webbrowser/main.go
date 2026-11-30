// Command webbrowser is the standalone cross-platform pure-Go web browser and
// local file renderer. It builds with CGO_ENABLED=0 for macOS (darwin/arm64),
// Windows 11 (windows/amd64, windows/arm64), and Linux (linux/amd64, linux/arm64).
package main

import (
	"context"
	"fmt"
	"os"

	"godeep/programs/webbrowser"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: webbrowser <URL|PATH> [URL|PATH ...]")
		os.Exit(2)
	}
	ctx := context.Background()
	for i, target := range os.Args[1:] {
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
