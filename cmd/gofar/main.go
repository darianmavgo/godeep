// Command gofar is GoFar, the standalone cross-platform pure-Go web browser
// and command-line HTTP/document client backed by github.com/imroc/req/v3.
// It builds with CGO_ENABLED=0 for macOS (darwin/arm64), Windows 11
// (windows/amd64, windows/arm64), and Linux (linux/amd64, linux/arm64).
//
// Pass URLs, domains, file paths, or Banquet paths to fetch/render them at
// the command line (using imroc/req with Chrome impersonation by default),
// or run with no arguments (or --gui) to open the Web Components GUI window.
package gofar

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"

	"godeep/apps/gofar"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func Main() {
	opts, err := gofar.ParseCLIArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(2)
	}
	if opts.Help {
		fmt.Println(gofar.CLIUsage)
		return
	}

	st := hostStore(opts.NoCache)
	ro := opts.RequestOptions(os.Stderr)
	client := gofar.NewReqClient(ro)

	if opts.GUI || (!opts.WantsCLI() && len(opts.Targets) == 0) {
		ln, err := net.Listen("tcp", opts.Addr)
		if err != nil {
			// Fall back to an ephemeral port if the default port is already in use.
			ln, err = net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
				os.Exit(1)
			}
		}
		u := "http://" + ln.Addr().String()
		fmt.Printf("GoFar running at %s\n", u)
		if !opts.NoOpen {
			openAppWindow(u)
		}
		fetch := gofar.CachedReqFetch(st, client, ro)
		h := gofar.NewHTTPHandler(os.ReadFile, fetch)
		if err := http.Serve(ln, h); err != nil {
			fmt.Fprintf(os.Stderr, "gofar: %v\n", err)
			os.Exit(1)
		}
		return
	}

	err = gofar.RunCLI(context.Background(), opts, gofar.CLIEnv{
		Out:      os.Stdout,
		Err:      os.Stderr,
		ReadFile: os.ReadFile,
		WriteFile: func(p string, data []byte) error {
			return os.WriteFile(p, data, 0o644)
		},
		Store:   st,
		Client:  client,
		ReqOpts: ro,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

// hostStore opens this host's godeep.db for GoFar's HTTP cache unless noCache is set.
func hostStore(noCache bool) *settings.Store {
	if noCache {
		return nil
	}
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return nil
	}
	return settings.Open(vol)
}
