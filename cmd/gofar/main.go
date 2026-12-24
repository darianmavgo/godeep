// Package gofar is `godeep gofar` and `godeep webterm` on a host: the browser
// without its window, which is in godeep's desktop.
package gofar

import (
	"context"
	"fmt"
	"os"

	"godeep/apps/gofar"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func Main() {
	opts, err := gofar.ParseCLIArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if opts.Help {
		fmt.Println(gofar.CLIUsage)
		return
	}
	if !opts.Headless {
		fmt.Fprintln(os.Stderr, "gofar: its window is in godeep's desktop; here use --headless with --dump-dom or --screenshot")
		os.Exit(2)
	}
	err = gofar.RunHeadless(context.Background(), opts, gofar.WebTermEnv{
		Out: os.Stdout,
		Err: os.Stderr,
		ReadFile: func(_ context.Context, path string) ([]byte, error) {
			return os.ReadFile(path)
		},
		Store: hostStore(false),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// hostStore opens this host's godeep.db, unless without is set.
func hostStore(without bool) *settings.Store {
	if without {
		return nil
	}
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return nil
	}
	return settings.Open(vol)
}
